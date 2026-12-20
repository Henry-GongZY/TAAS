package storage

import (
	"io"
	"strings"
	"testing"
)

func TestMockStorageRoundTrip(t *testing.T) {
	s := NewMockRemoteStorage()
	sum, err := s.UploadChunk("c1", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if sum != "5d41402abc4b2a76b9719d911017c592" {
		t.Fatalf("md5 = %s", sum)
	}
	r, err := s.DownloadChunk("c1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	if string(b) != "hello" {
		t.Fatalf("got %q", b)
	}
}

func TestMockStorageMissingChunk(t *testing.T) {
	if _, err := NewMockRemoteStorage().DownloadChunk("nope"); err == nil {
		t.Fatal("expected error")
	}
}
