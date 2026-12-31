//go:build !windows

package fio

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
)

// mountForTest mounts a controller backed by a mock store in a temp dir.
// The test is skipped when the environment cannot mount FUSE filesystems.
// skipOrFailNoFuse skips when FUSE cannot be mounted, unless TAAS_REQUIRE_FUSE
// is set (CI), where a silent skip would hide broken coverage.
func skipOrFailNoFuse(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("TAAS_REQUIRE_FUSE") != "" {
		t.Fatalf("FUSE required but not available: %v", err)
	}
	t.Skipf("FUSE not available: %v", err)
}

func mountForTest(t *testing.T, chunk int64) (string, *FileController, *storage.MockRemoteStorage) {
	t.Helper()
	mock := storage.NewMockRemoteStorage()
	c := NewFileController(chunk, mock)
	mnt := t.TempDir()
	srv, err := MountServer(mnt, c, os.Getenv("TAAS_FUSE_DEBUG") != "")
	if err != nil {
		skipOrFailNoFuse(t, err)
	}
	t.Cleanup(func() { _ = srv.Unmount() })
	return mnt, c, mock
}

func TestFuseWriteReadRoundTrip(t *testing.T) {
	mnt, c, mock := mountForTest(t, 4)
	p := filepath.Join(mnt, "hello.txt")
	if err := os.WriteFile(p, []byte("hello telegram!"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "hello telegram!" {
		t.Fatalf("read back: %q %v", got, err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Size() != 15 || st.IsDir() {
		t.Fatalf("stat: %+v %v", st, err)
	}
	fi, err := c.Stat("hello.txt")
	if err != nil || len(fi.Chunks) != 4 || mock.Len() != 4 {
		t.Fatalf("expected 4 chunks uploaded, got %v / remote %d (%v)", fi, mock.Len(), err)
	}
}

func TestFuseManySmallWritesUploadOnce(t *testing.T) {
	mnt, _, mock := mountForTest(t, 1<<20)
	f, err := os.Create(filepath.Join(mnt, "log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := f.WriteString("line\n"); err != nil {
			t.Fatal(err)
		}
	}
	if mock.Len() != 0 {
		t.Fatalf("data uploaded before close: %d chunks", mock.Len())
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if mock.Len() != 1 {
		t.Fatalf("remote chunks = %d, want exactly 1", mock.Len())
	}
	b, _ := os.ReadFile(filepath.Join(mnt, "log.txt"))
	if string(b) != strings.Repeat("line\n", 50) {
		t.Fatal("content mismatch")
	}
}

func TestFuseOverwriteAndAppend(t *testing.T) {
	mnt, _, mock := mountForTest(t, 4)
	p := filepath.Join(mnt, "f.txt")
	_ = os.WriteFile(p, []byte("0123456789"), 0644)
	if err := os.WriteFile(p, []byte("ab"), 0644); err != nil { // truncate + write
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "ab" {
		t.Fatalf("after overwrite: %q", b)
	}
	if mock.Len() != 1 {
		t.Fatalf("old chunks leaked: %d", mock.Len())
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("cdef")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "abcdef" {
		t.Fatalf("after append: %q", b)
	}
}

func TestFuseTruncate(t *testing.T) {
	mnt, _, _ := mountForTest(t, 4)
	p := filepath.Join(mnt, "t.txt")
	_ = os.WriteFile(p, []byte("0123456789"), 0644)
	if err := os.Truncate(p, 3); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "012" {
		t.Fatalf("got %q", b)
	}
	if err := os.Truncate(p, 6); err != nil { // extends with zeros
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "012\x00\x00\x00" {
		t.Fatalf("got %q", b)
	}
}

func TestFuseDirectoriesAndRename(t *testing.T) {
	mnt, _, _ := mountForTest(t, 4)
	if err := os.MkdirAll(filepath.Join(mnt, "a", "b"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mnt, "a", "b", "x.txt"), []byte("xx"), 0644)
	_ = os.WriteFile(filepath.Join(mnt, "a", "y.txt"), []byte("yy"), 0644)

	ents, err := os.ReadDir(filepath.Join(mnt, "a"))
	if err != nil || len(ents) != 2 || ents[0].Name() != "b" || !ents[0].IsDir() || ents[1].Name() != "y.txt" {
		t.Fatalf("readdir: %v %v", ents, err)
	}
	if err := os.Rename(filepath.Join(mnt, "a", "y.txt"), filepath.Join(mnt, "z.txt")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "z.txt")); string(b) != "yy" {
		t.Fatalf("renamed file: %q", b)
	}
	if err := os.Rename(filepath.Join(mnt, "a"), filepath.Join(mnt, "moved")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(mnt, "moved", "b", "x.txt")); string(b) != "xx" {
		t.Fatalf("file under renamed dir: %q", b)
	}
	if _, err := os.Stat(filepath.Join(mnt, "a")); !os.IsNotExist(err) {
		t.Fatalf("old dir still visible: %v", err)
	}
}

func TestFuseRemove(t *testing.T) {
	mnt, c, mock := mountForTest(t, 4)
	_ = os.MkdirAll(filepath.Join(mnt, "d"), 0755)
	p := filepath.Join(mnt, "d", "f.txt")
	_ = os.WriteFile(p, []byte("0123456789"), 0644)
	if err := os.Remove(filepath.Join(mnt, "d")); err == nil {
		t.Fatal("rmdir of non-empty directory must fail")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if mock.Len() != 0 {
		t.Fatalf("remote chunks left: %d", mock.Len())
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("file still visible: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mnt, "d")); err != nil {
		t.Fatalf("directory must survive deleting its last file: %v", err)
	}
	if err := os.Remove(filepath.Join(mnt, "d")); err != nil {
		t.Fatal(err)
	}
	if len(c.List()) != 0 {
		t.Fatal("index not empty")
	}
}

func TestFuseExclusiveCreateAndErrors(t *testing.T) {
	mnt, _, _ := mountForTest(t, 4)
	p := filepath.Join(mnt, "e.txt")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644); !os.IsExist(err) {
		t.Fatalf("second exclusive create: %v", err)
	}
	if _, err := os.ReadFile(filepath.Join(mnt, "nope")); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(mnt, "e.txt", "sub"), 0755); err == nil {
		t.Fatal("mkdir below a file must fail")
	}
}

func TestFuseChangesPersistToIndex(t *testing.T) {
	mock := storage.NewMockRemoteStorage()
	c := NewFileController(4, mock)
	idx := filepath.Join(t.TempDir(), "index.json")
	c.SetIndexPath(idx)
	mnt := t.TempDir()
	srv, err := MountServer(mnt, c, false)
	if err != nil {
		skipOrFailNoFuse(t, err)
	}
	_ = os.Mkdir(filepath.Join(mnt, "empty"), 0755)
	_ = os.WriteFile(filepath.Join(mnt, "keep.txt"), []byte("persist me"), 0644)
	_ = srv.Unmount()

	// "restart": a fresh controller on the same remote store and index file
	c2 := NewFileController(4, mock)
	if err := c2.LoadIndex(idx); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := c2.DownloadFile(t.Context(), "keep.txt", out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "persist me" {
		t.Fatalf("got %q", b)
	}
	if isDir, _, err := c2.Kind("empty"); err != nil || !isDir {
		t.Fatalf("empty dir lost: %v %v", isDir, err)
	}
	time.Sleep(10 * time.Millisecond)
}

func TestFuseWithEncryptionStoresOnlyCiphertext(t *testing.T) {
	mock := storage.NewMockRemoteStorage()
	enc, err := storage.NewEncryptedStorage(mock, bytes.Repeat([]byte{3}, storage.KeySize), true)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFileController(8, enc)
	mnt := t.TempDir()
	srv, err := MountServer(mnt, c, false)
	if err != nil {
		skipOrFailNoFuse(t, err)
	}
	t.Cleanup(func() { _ = srv.Unmount() })

	secret := "classified: the launch code is 0000"
	p := filepath.Join(mnt, "doc.txt")
	if err := os.WriteFile(p, []byte(secret), 0644); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != secret {
		t.Fatalf("read back through mount: %q %v", b, err)
	}
	fi, _ := c.Stat("doc.txt")
	for _, ch := range fi.Chunks {
		if ch.Ref.Enc == "" {
			t.Fatal("chunk not marked encrypted")
		}
		rc, err := mock.DownloadChunk(t.Context(), storage.ChunkRef{ID: ch.Ref.ID})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(rc)
		rc.Close()
		if bytes.Contains(raw, []byte("classified")) || bytes.Contains(raw, []byte("launch")) {
			t.Fatal("plaintext visible in remote storage")
		}
	}
}

func TestCreateAndRenameNoReplace(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "existing", "stay")
	put(t, c, "source", "other")
	if _, _, err := c.createIfAbsent("existing", true); err != ErrExists {
		t.Fatal(err)
	}
	if err := c.rename("source", "existing", true); err != ErrExists {
		t.Fatal(err)
	}
	fi, created, err := c.createIfAbsent("existing", false)
	if err != nil || created || fi.Size != 4 {
		t.Fatalf("existing file truncated: %+v %v", fi, err)
	}
	if _, created, err = c.createIfAbsent("new", true); err != nil || !created {
		t.Fatalf("new file: %v", err)
	}
}
