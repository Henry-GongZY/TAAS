package storage

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestMockStorageRoundTrip(t *testing.T) {
	s := NewMockRemoteStorage()
	ctx := context.Background()
	ref, err := s.UploadChunk(ctx, "c1", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.Hash != "5d41402abc4b2a76b9719d911017c592" || ref.Size != 5 || ref.ID != "c1" {
		t.Fatalf("unexpected ref %+v", ref)
	}
	r, err := s.DownloadChunk(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	if string(b) != "hello" {
		t.Fatalf("got %q", b)
	}
}

func TestMockStorageMissingChunk(t *testing.T) {
	s := NewMockRemoteStorage()
	if _, err := s.DownloadChunk(context.Background(), ChunkRef{ID: "nope"}); err == nil {
		t.Fatal("expected error")
	}
	if err := s.DeleteChunk(context.Background(), ChunkRef{ID: "nope"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestMockStorageDelete(t *testing.T) {
	s := NewMockRemoteStorage()
	ctx := context.Background()
	ref, _ := s.UploadChunk(ctx, "c1", strings.NewReader("x"))
	if err := s.DeleteChunk(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if s.Len() != 0 {
		t.Fatalf("len = %d", s.Len())
	}
}

func TestMockStorageCanceledContext(t *testing.T) {
	s := NewMockRemoteStorage()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.UploadChunk(ctx, "c", strings.NewReader("x")); err == nil {
		t.Fatal("expected context error")
	}
}
