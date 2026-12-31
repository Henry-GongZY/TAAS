package fio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
)

// flaky wraps a mock store with fault injection and call counting.
type flaky struct {
	*storage.MockRemoteStorage
	failUploadAt int32 // fail the Nth upload (1-based); 0 disables
	uploads      int32
	downloads    int32
	corrupt      bool
}

func (f *flaky) UploadChunk(ctx context.Context, name string, r io.Reader) (storage.ChunkRef, error) {
	if n := atomic.AddInt32(&f.uploads, 1); f.failUploadAt != 0 && n == f.failUploadAt {
		return storage.ChunkRef{}, errors.New("injected upload failure")
	}
	return f.MockRemoteStorage.UploadChunk(ctx, name, r)
}

func (f *flaky) DownloadChunk(ctx context.Context, ref storage.ChunkRef) (io.ReadCloser, error) {
	atomic.AddInt32(&f.downloads, 1)
	rc, err := f.MockRemoteStorage.DownloadChunk(ctx, ref)
	if err != nil || !f.corrupt {
		return rc, err
	}
	b, _ := io.ReadAll(rc)
	b[0] ^= 0xff
	return io.NopCloser(bytes.NewReader(b)), nil
}

func newFlaky() *flaky { return &flaky{MockRemoteStorage: storage.NewMockRemoteStorage()} }

func writeTmp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUploadDownloadRoundTrip(t *testing.T) {
	ctx := context.Background()
	content := "0123456789"
	c := NewFileController(4, newFlaky())
	fi, err := c.UploadFile(ctx, writeTmp(t, content), "doc")
	if err != nil {
		t.Fatal(err)
	}
	if len(fi.Chunks) != 3 || fi.Size != 10 {
		t.Fatalf("chunks=%d size=%d", len(fi.Chunks), fi.Size)
	}
	for i, want := range []int64{4, 4, 2} {
		if fi.Chunks[i].Size != want || fi.Chunks[i].Index != i {
			t.Fatalf("chunk %d: %+v", i, fi.Chunks[i])
		}
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := c.DownloadFile(ctx, "doc", out); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != content {
		t.Fatalf("got %q", got)
	}
}

func TestUploadExactMultipleOfChunkSize(t *testing.T) {
	c := NewFileController(4, newFlaky())
	fi, err := c.UploadFile(context.Background(), writeTmp(t, "01234567"), "f")
	if err != nil {
		t.Fatal(err)
	}
	if len(fi.Chunks) != 2 {
		t.Fatalf("chunks = %d", len(fi.Chunks))
	}
}

func TestEmptyFile(t *testing.T) {
	ctx := context.Background()
	c := NewFileController(4, newFlaky())
	fi, err := c.UploadFile(ctx, writeTmp(t, ""), "empty")
	if err != nil {
		t.Fatal(err)
	}
	if len(fi.Chunks) != 0 || fi.Size != 0 {
		t.Fatalf("%+v", fi)
	}
	if _, err := c.ReadAt(ctx, fi, make([]byte, 4), 0); err != io.EOF {
		t.Fatalf("err = %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := c.DownloadFile(ctx, "empty", out); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(out); st.Size() != 0 {
		t.Fatal("expected empty output")
	}
}

func TestReadAtRanges(t *testing.T) {
	ctx := context.Background()
	content := "0123456789"
	c := NewFileController(4, newFlaky())
	fi, _ := c.UploadFile(ctx, writeTmp(t, content), "f")
	cases := []struct {
		off  int64
		size int
		want string
	}{
		{0, 3, "012"},
		{2, 6, "234567"}, // spans three chunks
		{4, 4, "4567"},   // chunk aligned
		{8, 10, "89"},    // short read at tail
		{9, 1, "9"},
	}
	for _, tc := range cases {
		buf := make([]byte, tc.size)
		n, err := c.ReadAt(ctx, fi, buf, tc.off)
		if err != nil || string(buf[:n]) != tc.want {
			t.Errorf("off=%d size=%d: got %q err=%v want %q", tc.off, tc.size, buf[:n], err, tc.want)
		}
	}
	if _, err := c.ReadAt(ctx, fi, make([]byte, 1), 10); err != io.EOF {
		t.Fatalf("at EOF: %v", err)
	}
	if _, err := c.ReadAt(ctx, fi, make([]byte, 1), -1); err == nil {
		t.Fatal("expected negative offset error")
	}
}

func TestReadAtOnlyFetchesNeededChunksAndCaches(t *testing.T) {
	ctx := context.Background()
	st := newFlaky()
	c := NewFileController(4, st)
	fi, _ := c.UploadFile(ctx, writeTmp(t, "0123456789"), "f")
	buf := make([]byte, 2)
	for i := 0; i < 3; i++ {
		if _, err := c.ReadAt(ctx, fi, buf, 5); err != nil {
			t.Fatal(err)
		}
	}
	if st.downloads != 1 {
		t.Fatalf("downloads = %d, want 1 (cache + range selection)", st.downloads)
	}
}

func TestChecksumMismatchDetected(t *testing.T) {
	ctx := context.Background()
	st := newFlaky()
	c := NewFileController(4, st)
	fi, _ := c.UploadFile(ctx, writeTmp(t, "0123456789"), "f")
	st.corrupt = true
	if _, err := c.ReadAt(ctx, fi, make([]byte, 4), 0); !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := c.DownloadFile(ctx, "f", out); !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("output must not exist after failed download")
	}
	if _, err := os.Stat(out + ".part"); err == nil {
		t.Fatal("temp file must be cleaned up")
	}
}

func TestUploadFailureRollsBack(t *testing.T) {
	st := newFlaky()
	st.failUploadAt = 3
	c := NewFileController(4, st)
	if _, err := c.UploadFile(context.Background(), writeTmp(t, "0123456789"), "f"); err == nil {
		t.Fatal("expected error")
	}
	if st.Len() != 0 {
		t.Fatalf("leaked %d chunks", st.Len())
	}
	if _, err := c.Stat("f"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("file must not be recorded: %v", err)
	}
}

func TestOverwriteDropsOldChunks(t *testing.T) {
	ctx := context.Background()
	st := newFlaky()
	c := NewFileController(4, st)
	if _, err := c.UploadFile(ctx, writeTmp(t, "0123456789"), "f"); err != nil {
		t.Fatal(err)
	}
	fi, err := c.UploadFile(ctx, writeTmp(t, "ab"), "f")
	if err != nil {
		t.Fatal(err)
	}
	if st.Len() != 1 || len(fi.Chunks) != 1 {
		t.Fatalf("remote chunks = %d", st.Len())
	}
}

func TestDeleteFile(t *testing.T) {
	ctx := context.Background()
	st := newFlaky()
	c := NewFileController(4, st)
	_, _ = c.UploadFile(ctx, writeTmp(t, "0123456789"), "f")
	if err := c.DeleteFile(ctx, "f"); err != nil {
		t.Fatal(err)
	}
	if st.Len() != 0 {
		t.Fatalf("remote chunks = %d", st.Len())
	}
	if err := c.DeleteFile(ctx, "f"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestUploadErrors(t *testing.T) {
	c := NewFileController(4, newFlaky())
	ctx := context.Background()
	if _, err := c.UploadFile(ctx, "/no/such/file", "x"); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := c.UploadFile(ctx, t.TempDir(), "x"); err == nil {
		t.Fatal("expected error for directory")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.UploadFile(cctx, writeTmp(t, "abc"), "x"); err == nil {
		t.Fatal("expected context error")
	}
}

func TestDownloadUnknownFile(t *testing.T) {
	c := NewFileController(4, newFlaky())
	if err := c.DownloadFile(context.Background(), "nope", filepath.Join(t.TempDir(), "o")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestDefaultChunkSize(t *testing.T) {
	c := NewFileController(0, newFlaky())
	if c.config.MaxChunkSize != DefaultChunkSize || DefaultChunkSize >= 20*1024*1024 {
		t.Fatalf("chunk size = %d", c.config.MaxChunkSize)
	}
}

func TestLargeMultiChunkIntegrity(t *testing.T) {
	ctx := context.Background()
	content := strings.Repeat("abcdefghij", 1000)
	c := NewFileController(333, newFlaky())
	fi, err := c.UploadFile(ctx, writeTmp(t, content), "big")
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	buf := make([]byte, 77)
	for off := int64(0); ; {
		n, err := c.ReadAt(ctx, fi, buf, off)
		sb.Write(buf[:n])
		off += int64(n)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if sb.String() != content {
		t.Fatal("content mismatch after sequential ReadAt")
	}
}

func TestFailedIndexSavePreservesFiles(t *testing.T) {
	for _, op := range []string{"overwrite", "delete", "replace", "move-dir", "mkdir", "rmdir"} {
		t.Run(op, func(t *testing.T) {
			ctx := context.Background()
			store := newFlaky()
			c := NewFileController(4, store)
			put(t, c, "a/file", "original")
			put(t, c, "b", "target")
			if err := c.Mkdir("empty"); err != nil {
				t.Fatal(err)
			}
			index := filepath.Join(t.TempDir(), "index.json")
			if err := c.SaveIndex(index); err != nil {
				t.Fatal(err)
			}
			// A regular file cannot serve as the index's parent directory.
			c.SetIndexPath(filepath.Join(index, "invalid"))
			var err error
			switch op {
			case "overwrite":
				_, err = c.UploadFile(ctx, writeTmp(t, "changed"), "a/file")
			case "delete":
				err = c.DeleteFile(ctx, "a/file")
			case "replace":
				err = c.Rename("a/file", "b")
			case "move-dir":
				err = c.Rename("a", "moved")
			case "mkdir":
				err = c.Mkdir("new")
			case "rmdir":
				err = c.Rmdir("empty")
			}
			if err == nil {
				t.Fatal("expected index write error")
			}
			reopened := NewFileController(4, store)
			if err := reopened.LoadIndex(index); err != nil {
				t.Fatal(err)
			}
			for _, db := range []*FileController{reopened, c} {
				if !db.isDirLocked("empty") || db.isDirLocked("new") || db.isDirLocked("moved") {
					t.Error("directory changes survived failed save")
				}
				for name, want := range map[string]string{"a/file": "original", "b": "target"} {
					dest := filepath.Join(t.TempDir(), "out")
					if err := db.DownloadFile(ctx, name, dest); err != nil {
						t.Error(err)
						continue
					}
					if got, err := os.ReadFile(dest); err != nil || string(got) != want {
						t.Errorf("%s: got %q, %v", name, got, err)
					}
				}
			}
		})
	}
}

func TestReaderSurvivesRenameAndReplacement(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "x", "abcdefgh")
	fi, release, err := c.BeginRead("x")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	if err := c.Rename("x", "y"); err != nil {
		release()
		t.Fatal(err)
	}
	go func() {
		_, err := c.UploadReader(context.Background(), "y", strings.NewReader("new"), fi.ModTime)
		done <- err
	}()
	defer func() {
		release()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("cleanup blocked")
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		next, err := c.Stat("y")
		if err != nil {
			t.Fatal(err)
		}
		if next.Size == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replacement blocked index")
		}
		time.Sleep(time.Millisecond)
	}
	buf := make([]byte, 8)
	if _, err := c.ReadAt(context.Background(), fi, buf, 0); err != nil || string(buf) != "abcdefgh" {
		t.Fatalf("pinned read: %q %v", buf, err)
	}
}

func TestDownloadPreservesSiblingAndCancelledDestination(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "x", "payload")
	dest := writeTmp(t, "old")
	if err := os.WriteFile(dest+".part", []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.DownloadFile(ctx, "x", dest); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "old" {
		t.Fatal("cancel overwrote destination")
	}
	if err := c.DownloadFile(context.Background(), "x", dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest + ".part"); string(b) != "other" {
		t.Fatal("clobbered sibling")
	}
}

func TestCancelledDeleteKeepsOriginal(t *testing.T) {
	store := newFlaky()
	c := NewFileController(4, store)
	put(t, c, "x", "data")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.DeleteFile(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := c.Stat("x"); err != nil || store.Len() != 1 {
		t.Fatal("cancelled delete changed file")
	}
}
