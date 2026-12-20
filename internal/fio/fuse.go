package fio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

// Node is a FUSE inode backed by a FileInfo entry of the DirTree.
// It currently exposes a read-only view of the tree.
type Node struct {
	fs.Inode
	info *FileInfo
	ctrl *FileController
}

var (
	_ fs.NodeGetattrer = (*Node)(nil)
	_ fs.NodeLookuper  = (*Node)(nil)
	_ fs.NodeReaddirer = (*Node)(nil)
	_ fs.NodeOpener    = (*Node)(nil)
	_ fs.NodeReader    = (*Node)(nil)
)

// NewRoot returns the root inode for the given directory tree.
// ctrl is used to fetch file content from remote storage.
func NewRoot(dt *DirTree, ctrl *FileController) *Node {
	return &Node{info: &dt.Root, ctrl: ctrl}
}

func modeOf(info *FileInfo) uint32 {
	if info.IsDir {
		return syscall.S_IFDIR | 0755
	}
	return syscall.S_IFREG | 0644
}

func fillAttr(info *FileInfo, out *fuse.Attr) {
	out.Mode = modeOf(info)
	out.Size = uint64(info.Size)
	out.Nlink = 1
	out.SetTimes(&info.ModTime, &info.ModTime, &info.ModTime)
}

// Getattr returns attributes of the node.
func (n *Node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	fillAttr(n.info, &out.Attr)
	return fs.OK
}

// Lookup finds a child by name.
func (n *Node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if !n.info.IsDir {
		return nil, syscall.ENOTDIR
	}
	for i := range n.info.Children {
		child := &n.info.Children[i] // point at the real element, not a loop copy
		if child.Name == name {
			fillAttr(child, &out.Attr)
			ch := n.NewInode(ctx, &Node{info: child, ctrl: n.ctrl}, fs.StableAttr{Mode: modeOf(child) & syscall.S_IFMT})
			return ch, fs.OK
		}
	}
	return nil, syscall.ENOENT
}

// Readdir lists the children of a directory.
func (n *Node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	if !n.info.IsDir {
		return nil, syscall.ENOTDIR
	}
	entries := make([]fuse.DirEntry, 0, len(n.info.Children))
	for i := range n.info.Children {
		c := &n.info.Children[i]
		entries = append(entries, fuse.DirEntry{Name: c.Name, Mode: modeOf(c) & syscall.S_IFMT})
	}
	return fs.NewListDirStream(entries), fs.OK
}

// Open opens a file for reading (read-only for now).
func (n *Node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if n.info.IsDir {
		return nil, 0, syscall.EISDIR
	}
	if flags&(syscall.O_WRONLY|syscall.O_RDWR) != 0 {
		return nil, 0, syscall.EROFS
	}
	return nil, fuse.FOPEN_DIRECT_IO, fs.OK
}

// Read returns file content by fetching the overlapping chunks via the controller.
func (n *Node) Read(ctx context.Context, f fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if n.info.IsDir {
		return nil, syscall.EISDIR
	}
	if off >= n.info.Size || len(dest) == 0 {
		return fuse.ReadResultData(nil), fs.OK
	}
	if n.ctrl == nil {
		return nil, syscall.EIO
	}
	cnt, err := n.ctrl.ReadAt(ctx, n.info, dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:cnt]), fs.OK
}

// Mount mounts the tree at mountPoint and blocks until it is unmounted.
func Mount(mountPoint string, dt *DirTree, ctrl *FileController, debug bool) error {
	server, err := fs.Mount(mountPoint, NewRoot(dt, ctrl), &fs.Options{
		MountOptions: fuse.MountOptions{
			FsName: "taas",
			Name:   "taas",
			Debug:  debug,
		},
	})
	if err != nil {
		return fmt.Errorf("mount failed: %w", err)
	}
	server.Wait()
	return nil
}
