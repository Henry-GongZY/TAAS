package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
)

// ChunkRef identifies a chunk stored on the remote side.
// For Telegram this would carry file_id / message_id / chat_id information in ID.
type ChunkRef struct {
	ID   string `json:"id"`
	Size int64  `json:"size"` // plaintext size
	Hash string `json:"hash"` // md5 of the plaintext
	// Enc names the client-side encryption scheme applied to this chunk
	// ("" means stored as plaintext). Recording it per chunk makes it safe to
	// switch encryption on or off at any time.
	Enc string `json:"enc,omitempty"`
}

// RemoteStorage 是远程存储服务的抽象接口
type RemoteStorage interface {
	UploadChunk(ctx context.Context, chunkName string, chunkData io.Reader) (ChunkRef, error)
	DownloadChunk(ctx context.Context, ref ChunkRef) (io.ReadCloser, error)
	DeleteChunk(ctx context.Context, ref ChunkRef) error
}

// MockRemoteStorage 模拟远程存储
type MockRemoteStorage struct {
	chunks map[string][]byte
	mu     sync.Mutex
}

func NewMockRemoteStorage() *MockRemoteStorage {
	return &MockRemoteStorage{
		chunks: make(map[string][]byte),
	}
}

// Len returns the number of stored chunks.
func (s *MockRemoteStorage) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.chunks)
}

func (s *MockRemoteStorage) UploadChunk(ctx context.Context, chunkName string, chunkData io.Reader) (ChunkRef, error) {
	if err := ctx.Err(); err != nil {
		return ChunkRef{}, err
	}
	data, err := io.ReadAll(chunkData)
	if err != nil {
		return ChunkRef{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks[chunkName] = data
	sum := md5.Sum(data)
	return ChunkRef{ID: chunkName, Size: int64(len(data)), Hash: hex.EncodeToString(sum[:])}, nil
}

func (s *MockRemoteStorage) DownloadChunk(ctx context.Context, ref ChunkRef) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.chunks[ref.ID]
	if !ok {
		return nil, fmt.Errorf("chunk not found: %s", ref.ID)
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), data...))), nil
}

func (s *MockRemoteStorage) DeleteChunk(ctx context.Context, ref ChunkRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.chunks[ref.ID]; !ok {
		return fmt.Errorf("chunk not found: %s", ref.ID)
	}
	delete(s.chunks, ref.ID)
	return nil
}
