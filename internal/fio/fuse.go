//go:build !windows

package fio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// Node is a FUSE inode. It stores no metadata of its own: the path is derived
// from the inode tree on every call (so renames are followed automatically)
// and the state lives in the FileController.
type Node struct {
	fs.Inode
	ctrl *FileController

	hmu     sync.Mutex
	handles map[*writeHandle]struct{} // open writable handles; their buffers are the source of truth
}

func (n *Node) addHandle(h *writeHandle) {
	n.hmu.Lock()
	defer n.hmu.Unlock()
	if n.handles == nil {
		n.handles = make(map[*writeHandle]struct{})
	}
	n.handles[h] = struct{}{}
}

func (n *Node) removeHandle(h *writeHandle) {
	n.hmu.Lock()
	defer n.hmu.Unlock()
	delete(n.handles, h)
}

func (n *Node) openHandles() []*writeHandle {
	n.hmu.Lock()
	defer n.hmu.Unlock()
	out := make([]*writeHandle, 0, len(n.handles))
	for h := range n.handles {
		out = append(out, h)
	}
	return out
}

var (
	_ fs.NodeGetattrer = (*Node)(nil)
	_ fs.NodeSetattrer = (*Node)(nil)
	_ fs.NodeLookuper  = (*Node)(nil)
	_ fs.NodeReaddirer = (*Node)(nil)
	_ fs.NodeOpener    = (*Node)(nil)
	_ fs.NodeReader    = (*Node)(nil)
	_ fs.NodeCreater   = (*Node)(nil)
	_ fs.NodeMkdirer   = (*Node)(nil)
	_ fs.NodeUnlinker  = (*Node)(nil)
	_ fs.NodeRmdirer   = (*Node)(nil)
	_ fs.NodeRenamer   = (*Node)(nil)
)

// NewRoot returns the root inode backed by ctrl.
func NewRoot(ctrl *FileController) *Node { return &Node{ctrl: ctrl} }

func (n *Node) path() string { return cleanName(n.Path(n.Root())) }

func joinPath(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func errno(err error) syscall.Errno {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrNotFound):
		return syscall.ENOENT
	case errors.Is(err, ErrExists):
		return syscall.EEXIST
	case errors.Is(err, ErrNotEmpty):
		return syscall.ENOTEMPTY
	case errors.Is(err, ErrIsDir):
		return syscall.EISDIR
	case errors.Is(err, ErrNotDir):
		return syscall.ENOTDIR
	case errors.Is(err, ErrInvalidName):
		return syscall.EINVAL
	case errors.Is(err, context.Canceled):
		return syscall.EINTR
	default:
		return syscall.EIO
	}
}

func fillDirAttr(out *fuse.Attr) {
	now := time.Now()
	out.Mode = syscall.S_IFDIR | 0755
	out.Nlink = 2
	out.SetTimes(&now, &now, &now)
}

func fillFileAttr(fi *FileInfo, out *fuse.Attr) {
	out.Mode = syscall.S_IFREG | 0644
	out.Size = uint64(fi.Size)
	out.Nlink = 1
	out.Blocks = (uint64(fi.Size) + 511) / 512
	out.SetTimes(&fi.ModTime, &fi.ModTime, &fi.ModTime)
}

// Getattr returns attributes of the node.
func (n *Node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if wh, ok := f.(*writeHandle); ok {
		return wh.Getattr(ctx, out)
	}
	if hs := n.openHandles(); len(hs) > 0 { // report the size being written, not the last flushed one
		return hs[0].Getattr(ctx, out)
	}
	isDir, fi, err := n.ctrl.Kind(n.path())
	if err != nil {
		return errno(err)
	}
	if isDir {
		fillDirAttr(&out.Attr)
	} else {
		fillFileAttr(fi, &out.Attr)
	}
	return fs.OK
}

// Setattr supports truncation (size); other attributes are accepted and ignored.
func (n *Node) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	size, hasSize := in.GetSize()
	if hasSize {
		if wh, ok := f.(*writeHandle); ok {
			if e := wh.Truncate(size); e != 0 {
				return e
			}
		} else if hs := n.openHandles(); len(hs) > 0 {
			// truncate(2) / open(O_TRUNC) arrives without a handle: apply it to
			// every open buffer and flush so read-only readers cannot observe
			// stale content (even if close(2) already ran and Release is pending).
			for _, h := range hs {
				if e := h.Truncate(size); e != 0 {
					return e
				}
				if e := h.Flush(ctx); e != 0 {
					return e
				}
			}
		} else {
			isDir, fi, err := n.ctrl.Kind(n.path())
			if err != nil {
				return errno(err)
			}
			if isDir {
				return syscall.EISDIR
			}
			if uint64(fi.Size) != size {
				wh, e := newWriteHandle(ctx, n, true)
				if e != 0 {
					return e
				}
				defer wh.Release(ctx)
				if e := wh.Truncate(size); e != 0 {
					return e
				}
				if e := wh.Flush(ctx); e != 0 {
					return e
				}
			}
		}
	}
	return n.Getattr(ctx, f, out)
}

func (n *Node) child(ctx context.Context, name string, isDir bool) *fs.Inode {
	mode := uint32(syscall.S_IFREG)
	if isDir {
		mode = syscall.S_IFDIR
	}
	if ch := n.GetChild(name); ch != nil && ch.Mode()&syscall.S_IFMT == mode {
		return ch
	}
	return n.NewInode(ctx, &Node{ctrl: n.ctrl}, fs.StableAttr{Mode: mode})
}

// Lookup finds a child by name.
func (n *Node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	isDir, fi, err := n.ctrl.Kind(joinPath(n.path(), name))
	if err != nil {
		return nil, errno(err)
	}
	if isDir {
		fillDirAttr(&out.Attr)
	} else {
		fillFileAttr(fi, &out.Attr)
	}
	return n.child(ctx, name, isDir), fs.OK
}

// Readdir lists the children of a directory.
func (n *Node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	list, err := n.ctrl.ListDir(n.path())
	if err != nil {
		return nil, errno(err)
	}
	entries := make([]fuse.DirEntry, 0, len(list))
	for _, e := range list {
		mode := uint32(syscall.S_IFREG)
		if e.IsDir {
			mode = syscall.S_IFDIR
		}
		entries = append(entries, fuse.DirEntry{Name: e.Name, Mode: mode})
	}
	return fs.NewListDirStream(entries), fs.OK
}

// Open opens a file. Read-only opens read chunks on demand; writable opens are
// buffered in a local temp file and uploaded on Flush.
func (n *Node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	isDir, _, err := n.ctrl.Kind(n.path())
	if err != nil {
		return nil, 0, errno(err)
	}
	if isDir {
		return nil, 0, syscall.EISDIR
	}
	if flags&(syscall.O_WRONLY|syscall.O_RDWR) == 0 {
		return nil, fuse.FOPEN_DIRECT_IO, fs.OK
	}
	wh, e := newWriteHandle(ctx, n, flags&syscall.O_TRUNC == 0)
	if e != 0 {
		return nil, 0, e
	}
	if flags&syscall.O_TRUNC != 0 {
		wh.dirty = true
	}
	return wh, fuse.FOPEN_DIRECT_IO, fs.OK
}

// Read returns file content by fetching the overlapping chunks via the controller.
func (n *Node) Read(ctx context.Context, f fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if wh, ok := f.(*writeHandle); ok {
		return wh.Read(ctx, dest, off)
	}
	fi, release, err := n.ctrl.BeginRead(n.path())
	if err != nil {
		return nil, errno(err)
	}
	defer release()
	if off >= fi.Size || len(dest) == 0 {
		return fuse.ReadResultData(nil), fs.OK
	}
	cnt, err := n.ctrl.ReadAt(ctx, fi, dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:cnt]), fs.OK
}

// Create makes a new, empty file and returns a writable handle.
func (n *Node) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	full := joinPath(n.path(), name)
	fi, created, err := n.ctrl.createIfAbsent(full, flags&syscall.O_EXCL != 0)
	if err != nil {
		return nil, nil, 0, errno(err)
	}
	ch := n.child(ctx, name, false)
	wh, e := newWriteHandle(ctx, ch.Operations().(*Node), !created && flags&syscall.O_TRUNC == 0)
	if e != 0 {
		return nil, nil, 0, e
	}
	if !created && flags&syscall.O_TRUNC != 0 {
		wh.dirty = true
	}
	fillFileAttr(fi, &out.Attr)
	return ch, wh, fuse.FOPEN_DIRECT_IO, fs.OK
}

// Serialize existence checks with publication. A concurrent creator must
// never cause an existing file to be replaced by an empty placeholder.
func (c *FileController) createIfAbsent(name string, exclusive bool) (fi *FileInfo, created bool, err error) {
	err = c.updateIndex(func() error {
		if err := c.checkWritableLocked(name); err != nil {
			return err
		}
		fi = c.fileDB[name]
		if fi != nil {
			if exclusive {
				return ErrExists
			}
			return nil
		}
		fi = &FileInfo{Name: name, Path: name, ModTime: time.Now(), readers: new(sync.WaitGroup)}
		c.fileDB[name] = fi
		created = true
		return nil
	})
	return
}

// Mkdir creates a directory.
func (n *Node) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if err := n.ctrl.Mkdir(joinPath(n.path(), name)); err != nil {
		return nil, errno(err)
	}
	fillDirAttr(&out.Attr)
	return n.child(ctx, name, true), fs.OK
}

// Unlink deletes a file.
func (n *Node) Unlink(ctx context.Context, name string) syscall.Errno {
	return errno(n.ctrl.DeleteFile(ctx, joinPath(n.path(), name)))
}

// Rmdir deletes an empty directory.
func (n *Node) Rmdir(ctx context.Context, name string) syscall.Errno {
	return errno(n.ctrl.Rmdir(joinPath(n.path(), name)))
}

// Rename moves a file or directory (index-only, no data is transferred).
func (n *Node) Rename(ctx context.Context, name string, newParent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	np, ok := newParent.(*Node)
	if !ok {
		return syscall.EINVAL
	}
	if flags&2 != 0 { // RENAME_EXCHANGE
		return syscall.ENOTSUP
	}
	return errno(n.ctrl.rename(joinPath(n.path(), name), joinPath(np.path(), newName), flags&1 != 0))
}

// writeHandle buffers writes in a local temp file; the data is uploaded as
// chunks on Flush (i.e. on close(2)), so many small writes cost one upload.
type writeHandle struct {
	mu    sync.Mutex
	node  *Node
	tmp   *os.File
	dirty bool
}

var (
	_ fs.FileReader    = (*writeHandle)(nil)
	_ fs.FileWriter    = (*writeHandle)(nil)
	_ fs.FileFlusher   = (*writeHandle)(nil)
	_ fs.FileReleaser  = (*writeHandle)(nil)
	_ fs.FileGetattrer = (*writeHandle)(nil)
)

// newWriteHandle creates the temp buffer, optionally preloaded with the current content.
func newWriteHandle(ctx context.Context, n *Node, preload bool) (*writeHandle, syscall.Errno) {
	tmp, err := os.CreateTemp("", "taas-write-*")
	if err != nil {
		return nil, syscall.EIO
	}
	wh := &writeHandle{node: n, tmp: tmp}
	n.addHandle(wh)
	if preload {
		fi, release, err := n.ctrl.BeginRead(n.path())
		if err != nil && !errors.Is(err, ErrNotFound) {
			wh.Release(ctx)
			return nil, errno(err)
		}
		if err == nil {
			defer release()
			buf := make([]byte, 1<<20)
			for off := int64(0); off < fi.Size; {
				cnt, rerr := n.ctrl.ReadAt(ctx, fi, buf, off)
				if cnt > 0 {
					if _, werr := tmp.WriteAt(buf[:cnt], off); werr != nil {
						wh.Release(ctx)
						return nil, syscall.EIO
					}
					off += int64(cnt)
				}
				if rerr != nil {
					if errors.Is(rerr, io.EOF) {
						break
					}
					wh.Release(ctx)
					return nil, syscall.EIO
				}
			}
		}
	}
	return wh, 0
}

func (h *writeHandle) Write(ctx context.Context, data []byte, off int64) (uint32, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cnt, err := h.tmp.WriteAt(data, off)
	if err != nil {
		return uint32(cnt), syscall.EIO
	}
	h.dirty = true
	return uint32(cnt), fs.OK
}

func (h *writeHandle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cnt, err := h.tmp.ReadAt(dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:cnt]), fs.OK
}

func (h *writeHandle) Getattr(ctx context.Context, out *fuse.AttrOut) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := h.tmp.Stat()
	if err != nil {
		return syscall.EIO
	}
	now := time.Now()
	out.Mode = syscall.S_IFREG | 0644
	out.Size = uint64(st.Size())
	out.Nlink = 1
	out.SetTimes(&now, &now, &now)
	return fs.OK
}

// Truncate resizes the buffered content.
func (h *writeHandle) Truncate(size uint64) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.tmp.Truncate(int64(size)); err != nil {
		return syscall.EIO
	}
	h.dirty = true
	return fs.OK
}

// Flush uploads the buffered content if it changed since the last flush.
func (h *writeHandle) Flush(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.flushLocked(ctx)
}

func (h *writeHandle) flushLocked(ctx context.Context) syscall.Errno {
	if !h.dirty {
		return fs.OK
	}
	st, err := h.tmp.Stat()
	if err != nil {
		return syscall.EIO
	}
	r := io.NewSectionReader(h.tmp, 0, st.Size())
	if _, err := h.node.ctrl.UploadReader(ctx, h.node.path(), r, time.Now()); err != nil {
		return errno(err) // dirty stays set, so a later flush retries
	}
	h.dirty = false
	return fs.OK
}

// Release flushes any remaining dirty data and discards the temp buffer.
func (h *writeHandle) Release(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dirty {
		_ = h.flushLocked(ctx)
	}
	h.node.removeHandle(h)
	name := h.tmp.Name()
	h.tmp.Close()
	os.Remove(name)
	return fs.OK
}

// MountServer mounts the controller's files at mountPoint and returns the running server.
func MountServer(mountPoint string, ctrl *FileController, debug bool) (*fuse.Server, error) {
	server, err := fs.Mount(mountPoint, NewRoot(ctrl), &fs.Options{
		MountOptions: fuse.MountOptions{
			FsName: "taas",
			Name:   "taas",
			Debug:  debug,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("mount failed: %w", err)
	}
	return server, nil
}

// Mount mounts the files at mountPoint and blocks until it is unmounted.
func Mount(mountPoint string, ctrl *FileController, debug bool) error {
	server, err := MountServer(mountPoint, ctrl, debug)
	if err != nil {
		return err
	}
	server.Wait()
	return nil
}
