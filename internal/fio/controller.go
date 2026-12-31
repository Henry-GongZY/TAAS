package fio

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"github.com/Henry-GongZY/TAAS/pkg"
)

const (
	// B represents 1 byte
	B = 1
	// KB represents 1 kilobyte (1024 bytes)
	KB uint64 = 1 << (10 * iota)
	// MB represents 1 megabyte (1024 KB)
	MB
	// GB represents 1 gigabyte (1024 MB)
	GB
	// TB represents 1 terabyte (1024 GB)
	TB
)

const (
	// DefaultChunkSize stays below the 20MB download limit of the standard Telegram Bot API.
	DefaultChunkSize int64 = 19 * 1024 * 1024
	// DefaultCacheChunks is the number of chunks kept in the in-memory LRU cache.
	DefaultCacheChunks = 8
)

var (
	// ErrNotFound is returned when a remote file or directory is unknown.
	ErrNotFound = errors.New("file not found")
	// ErrChecksum is returned when a chunk fails integrity verification.
	ErrChecksum = errors.New("chunk checksum mismatch")
	// ErrExists is returned when the target name is already taken.
	ErrExists = errors.New("already exists")
	// ErrNotEmpty is returned when removing or replacing a non-empty directory.
	ErrNotEmpty = errors.New("directory not empty")
	// ErrIsDir is returned when a file operation targets a directory.
	ErrIsDir = errors.New("is a directory")
	// ErrNotDir is returned when a path component is a file instead of a directory.
	ErrNotDir = errors.New("not a directory")
	// ErrInvalidName is returned for empty names or impossible moves.
	ErrInvalidName = errors.New("invalid name")
)

type FileConfig struct {
	MaxChunkSize int64
	CacheChunks  int
}

// FileController Manage upload and download.
type FileController struct {
	config        *FileConfig
	remoteStorage storage.RemoteStorage
	cache         *chunkCache

	mu     sync.RWMutex
	fileDB map[string]*FileInfo // keyed by clean "a/b/c" name; entries are never mutated in place
	dirs   map[string]struct{}  // explicitly created (possibly empty) directories

	persistMu sync.Mutex
	indexPath string
}

// NewFileController creates a controller. A non-positive size selects DefaultChunkSize.
func NewFileController(size int64, store storage.RemoteStorage) *FileController {
	if size <= 0 {
		size = DefaultChunkSize
	}
	return &FileController{
		config: &FileConfig{
			MaxChunkSize: size,
			CacheChunks:  DefaultCacheChunks,
		},
		remoteStorage: store,
		cache:         newChunkCache(DefaultCacheChunks),
		fileDB:        make(map[string]*FileInfo),
		dirs:          make(map[string]struct{}),
	}
}

// SetIndexPath enables auto-saving: every mutation persists the index to path.
func (c *FileController) SetIndexPath(p string) {
	c.persistMu.Lock()
	c.indexPath = p
	c.persistMu.Unlock()
}

// Close closes the underlying remote storage if it implements io.Closer.
func (c *FileController) Close() error {
	if cl, ok := c.remoteStorage.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// updateIndex publishes a mutation only after auto-save succeeds. Entries are
// immutable, so shallow map copies suffice. Mutators validate before writing
// and must not call remote storage while the index is locked.
func (c *FileController) updateIndex(change func() error) error {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.indexPath == "" {
		return change()
	}
	files, dirs := c.fileDB, c.dirs
	c.fileDB, c.dirs = maps.Clone(files), maps.Clone(dirs)
	if err := change(); err != nil {
		c.fileDB, c.dirs = files, dirs
		return err
	}
	if err := c.saveIndexLocked(c.indexPath); err != nil {
		c.fileDB, c.dirs = files, dirs
		return fmt.Errorf("save index: %w", err)
	}
	return nil
}

// cleanName normalises a remote name to "a/b/c" form ("" is the root).
func cleanName(n string) string {
	return strings.Trim(path.Clean("/"+n), "/")
}

func parentOf(name string) string {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return ""
	}
	return name[:i]
}

// UploadFile splits the local file at filePath into chunks, uploads them and
// records the result under remoteName. If any chunk fails, already uploaded
// chunks are removed (best effort) and nothing is recorded.
func (c *FileController) UploadFile(ctx context.Context, filePath, remoteName string) (*FileInfo, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filePath, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s is a directory", filePath)
	}
	return c.UploadReader(ctx, remoteName, f, st.ModTime())
}

// UploadReader chunks and uploads everything r yields and records it as remoteName,
// replacing any previous version.
func (c *FileController) UploadReader(ctx context.Context, remoteName string, r io.Reader, modTime time.Time) (*FileInfo, error) {
	name := cleanName(remoteName)
	if name == "" {
		return nil, ErrInvalidName
	}
	if err := c.checkWritable(name); err != nil {
		return nil, err
	}
	// A unique id per upload keeps chunk names distinct, so overwriting a file
	// never clobbers (or deletes) the chunks of the other version.
	uploadID, err := newUploadID()
	if err != nil {
		return nil, err
	}
	fi := &FileInfo{readers: new(sync.WaitGroup), Name: name, Path: name, ModTime: modTime}
	for idx := 0; ; idx++ {
		if err := ctx.Err(); err != nil {
			c.rollback(fi.Chunks)
			return nil, err
		}
		var bb bytes.Buffer
		n, rerr := io.CopyN(&bb, r, c.config.MaxChunkSize)
		if n > 0 {
			ci, uerr := c.uploadChunk(ctx, name+"."+uploadID, idx, bb.Bytes())
			if uerr != nil {
				c.rollback(fi.Chunks)
				return nil, uerr
			}
			fi.Chunks = append(fi.Chunks, ci)
			fi.Size += n
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			c.rollback(fi.Chunks)
			return nil, rerr
		}
	}

	var old *FileInfo
	if err := c.updateIndex(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.checkWritableLocked(name); err != nil {
			return err
		}
		old = c.fileDB[name]
		c.fileDB[name] = fi
		return nil
	}); err != nil {
		c.rollback(fi.Chunks)
		return nil, err
	}
	if old != nil {
		old.readers.Wait()
		c.rollback(old.Chunks)
	}
	return fi, nil
}

func (c *FileController) checkWritable(name string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.checkWritableLocked(name)
}

// checkWritableLocked verifies name is not a directory and no ancestor is a file.
func (c *FileController) checkWritableLocked(name string) error {
	if c.isDirLocked(name) {
		return ErrIsDir
	}
	for p := parentOf(name); p != ""; p = parentOf(p) {
		if _, ok := c.fileDB[p]; ok {
			return ErrNotDir
		}
	}
	return nil
}

func (c *FileController) uploadChunk(ctx context.Context, name string, idx int, data []byte) (ChunkInfo, error) {
	hash, err := pkg.GetFileMD5(data, pkg.BUFFER)
	if err != nil {
		return ChunkInfo{}, err
	}
	chunkName := fmt.Sprintf("%s.part%06d", name, idx)
	ref, err := c.remoteStorage.UploadChunk(ctx, chunkName, bytes.NewReader(data))
	if err != nil {
		return ChunkInfo{}, fmt.Errorf("upload chunk %d: %w", idx, err)
	}
	if ref.Hash != "" && ref.Hash != hash {
		_ = c.remoteStorage.DeleteChunk(context.Background(), ref)
		return ChunkInfo{}, fmt.Errorf("upload chunk %d: %w", idx, ErrChecksum)
	}
	return ChunkInfo{Index: idx, Size: int64(len(data)), Hash: hash, Ref: ref}, nil
}

func (c *FileController) rollback(chunks []ChunkInfo) {
	for _, ch := range chunks {
		c.cache.Remove(ch.Ref.ID)
		_ = c.remoteStorage.DeleteChunk(context.Background(), ch.Ref)
	}
}

// Stat returns the recorded metadata of a remote file.
func (c *FileController) Stat(remoteName string) (*FileInfo, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	fi, ok := c.fileDB[cleanName(remoteName)]
	if !ok {
		return nil, ErrNotFound
	}
	return fi, nil
}

// BeginRead pins a version until release. Register under the index lock:
// after replacement no new reader can join the retired version. Cleanup
// waits outside the lock, so unrelated files remain accessible.
func (c *FileController) BeginRead(name string) (*FileInfo, func(), error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	fi := c.fileDB[cleanName(name)]
	if fi == nil {
		return nil, nil, ErrNotFound
	}
	fi.readers.Add(1)
	return fi, fi.readers.Done, nil
}

// DownloadFile publishes a complete verified download by atomic rename.
func (c *FileController) DownloadFile(ctx context.Context, fileName, savePath string) error {
	fi, release, err := c.BeginRead(fileName)
	if err != nil {
		return fmt.Errorf("%s: %w", fileName, err)
	}
	defer release()
	out, err := os.CreateTemp(filepath.Dir(savePath), ".taas-download-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	for _, ch := range fi.Chunks {
		data, err := c.loadChunk(ctx, ch)
		if err != nil {
			return err
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmp, savePath); err != nil {
		return err
	}
	ok = true
	return nil
}

// ReadAt reads up to len(p) bytes of fi starting at off, fetching only the
// chunks that overlap the requested range. It returns io.EOF when off is at
// or beyond the end of the file.
func (c *FileController) ReadAt(ctx context.Context, fi *FileInfo, p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= fi.Size {
		return 0, io.EOF
	}
	n := 0
	var start int64
	for _, ch := range fi.Chunks {
		end := start + ch.Size
		cur := off + int64(n)
		if cur >= end {
			start = end
			continue
		}
		data, err := c.loadChunk(ctx, ch)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], data[cur-start:])
		if n == len(p) {
			break
		}
		start = end
	}
	if n < len(p) && int64(n) < fi.Size-off {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

// DeleteFile removes a file's chunks from remote storage and the index.
func (c *FileController) DeleteFile(ctx context.Context, fileName string) error {
	name := cleanName(fileName)
	var fi *FileInfo
	if err := c.updateIndex(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		fi = c.fileDB[name]
		if fi == nil {
			if c.isDirLocked(name) {
				return fmt.Errorf("%s: %w", fileName, ErrIsDir)
			}
			return fmt.Errorf("%s: %w", fileName, ErrNotFound)
		}
		delete(c.fileDB, name)
		c.keepParentLocked(name)
		return nil
	}); err != nil {
		return err
	}

	fi.readers.Wait()
	var firstErr error
	for _, ch := range fi.Chunks {
		c.cache.Remove(ch.Ref.ID)
		if err := c.remoteStorage.DeleteChunk(ctx, ch.Ref); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// loadChunk returns verified chunk data, using the LRU cache when possible.
func (c *FileController) loadChunk(ctx context.Context, ch ChunkInfo) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if data, ok := c.cache.Get(ch.Ref.ID); ok {
		return data, nil
	}
	rc, err := c.remoteStorage.DownloadChunk(ctx, ch.Ref)
	if err != nil {
		return nil, fmt.Errorf("download chunk %d: %w", ch.Index, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, fmt.Errorf("download chunk %d: %w", ch.Index, err)
	}
	if int64(len(data)) != ch.Size {
		return nil, fmt.Errorf("chunk %d: size %d, want %d: %w", ch.Index, len(data), ch.Size, ErrChecksum)
	}
	if h, _ := pkg.GetFileMD5(data, pkg.BUFFER); h != ch.Hash {
		return nil, fmt.Errorf("chunk %d: %w", ch.Index, ErrChecksum)
	}
	c.cache.Put(ch.Ref.ID, data)
	return data, nil
}

func newUploadID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
