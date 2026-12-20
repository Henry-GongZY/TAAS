package fio

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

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
	// ErrNotFound is returned when a remote file name is unknown.
	ErrNotFound = errors.New("file not found")
	// ErrChecksum is returned when a chunk fails integrity verification.
	ErrChecksum = errors.New("chunk checksum mismatch")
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
	fileDB map[string]*FileInfo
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
	}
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

	// A unique id per upload keeps chunk names distinct, so overwriting a file
	// never clobbers (or deletes) the chunks of the other version.
	uploadID, err := newUploadID()
	if err != nil {
		return nil, err
	}
	fi := &FileInfo{Name: remoteName, Path: remoteName, Size: st.Size(), ModTime: st.ModTime()}
	buf := make([]byte, c.config.MaxChunkSize)
	for idx := 0; ; idx++ {
		n, rerr := io.ReadFull(f, buf)
		if n > 0 {
			ci, uerr := c.uploadChunk(ctx, remoteName+"."+uploadID, idx, buf[:n])
			if uerr != nil {
				c.rollback(fi.Chunks)
				return nil, uerr
			}
			fi.Chunks = append(fi.Chunks, ci)
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			c.rollback(fi.Chunks)
			return nil, rerr
		}
	}

	c.mu.Lock()
	old := c.fileDB[remoteName]
	c.fileDB[remoteName] = fi
	c.mu.Unlock()
	if old != nil { // overwrite: drop the previous version's chunks
		c.rollback(old.Chunks)
	}
	return fi, nil
}

func (c *FileController) uploadChunk(ctx context.Context, name string, idx int, data []byte) (ChunkInfo, error) {
	hash, err := pkg.GetFileMD5(data, pkg.BUFFER)
	if err != nil {
		return ChunkInfo{}, err
	}
	chunkName := fmt.Sprintf("%s.part%06d", name, idx)
	ref, err := c.remoteStorage.UploadChunk(ctx, chunkName, bytesReader(data))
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
	fi, ok := c.fileDB[remoteName]
	if !ok {
		return nil, ErrNotFound
	}
	return fi, nil
}

// DownloadFile Download a whole file
func (c *FileController) DownloadFile(ctx context.Context, fileName, savePath string) error {
	fi, err := c.Stat(fileName)
	if err != nil {
		return fmt.Errorf("%s: %w", fileName, err)
	}
	tmp := savePath + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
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
	return n, nil
}

// DeleteFile removes a file's chunks from remote storage and the index.
func (c *FileController) DeleteFile(ctx context.Context, fileName string) error {
	c.mu.Lock()
	fi, ok := c.fileDB[fileName]
	if ok {
		delete(c.fileDB, fileName)
	}
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("%s: %w", fileName, ErrNotFound)
	}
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

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

func newUploadID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
