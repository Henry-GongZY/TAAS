package fio

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func put(t *testing.T, c *FileController, name, content string) {
	t.Helper()
	if _, err := c.UploadReader(context.Background(), name, bytes.NewReader([]byte(content)), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func names(es []DirEntry) []string {
	var out []string
	for _, e := range es {
		n := e.Name
		if e.IsDir {
			n += "/"
		}
		out = append(out, n)
	}
	return out
}

func TestUploadReaderCountsSizeAndChunks(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "/x//y.txt", "0123456789") // name is normalised
	fi, err := c.Stat("x/y.txt")
	if err != nil || fi.Size != 10 || len(fi.Chunks) != 3 {
		t.Fatalf("%+v %v", fi, err)
	}
	if _, err := c.UploadReader(context.Background(), "", bytes.NewReader(nil), time.Now()); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("empty name: %v", err)
	}
}

func TestUploadReaderPathConflicts(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "a/b", "x")
	if _, err := c.UploadReader(context.Background(), "a", bytes.NewReader([]byte("y")), time.Now()); !errors.Is(err, ErrIsDir) {
		t.Fatalf("file over dir: %v", err)
	}
	if _, err := c.UploadReader(context.Background(), "a/b/c", bytes.NewReader([]byte("y")), time.Now()); !errors.Is(err, ErrNotDir) {
		t.Fatalf("file below file: %v", err)
	}
}

func TestListDirMixed(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "a.txt", "1")
	put(t, c, "d/b.txt", "2")
	put(t, c, "d/e/c.txt", "3")
	_ = c.Mkdir("empty")
	root, err := c.ListDir("")
	if err != nil || len(root) != 3 {
		t.Fatalf("root = %v %v", names(root), err)
	}
	if got := names(root); got[0] != "a.txt" || got[1] != "d/" || got[2] != "empty/" {
		t.Fatalf("root = %v", got)
	}
	d, _ := c.ListDir("d")
	if got := names(d); len(got) != 2 || got[0] != "b.txt" || got[1] != "e/" {
		t.Fatalf("d = %v", got)
	}
	if _, err := c.ListDir("a.txt"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("list file: %v", err)
	}
	if _, err := c.ListDir("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list missing: %v", err)
	}
}

func TestMkdirRmdir(t *testing.T) {
	c := NewFileController(4, newFlaky())
	if err := c.Mkdir("a/b"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir("a/b"); !errors.Is(err, ErrExists) {
		t.Fatalf("dup mkdir: %v", err)
	}
	if err := c.Rmdir("a"); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("rmdir non-empty: %v", err)
	}
	if err := c.Rmdir("a/b"); err != nil {
		t.Fatal(err)
	}
	if isDir, _, err := c.Kind("a"); err != nil || !isDir {
		t.Fatalf("parent should remain: %v %v", isDir, err)
	}
	put(t, c, "f", "x")
	if err := c.Mkdir("f/sub"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("mkdir under file: %v", err)
	}
	if err := c.Rmdir("f"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("rmdir file: %v", err)
	}
	if err := c.Rmdir("ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rmdir missing: %v", err)
	}
}

func TestRenameFileReplacesAndFreesOldChunks(t *testing.T) {
	st := newFlaky()
	c := NewFileController(4, st)
	put(t, c, "old", "0123456789") // 3 chunks
	put(t, c, "dst", "abcd")       // 1 chunk, will be replaced
	if err := c.Rename("old", "dst"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stat("old"); !errors.Is(err, ErrNotFound) {
		t.Fatal("old name still present")
	}
	fi, err := c.Stat("dst")
	if err != nil || fi.Size != 10 || fi.Name != "dst" {
		t.Fatalf("%+v %v", fi, err)
	}
	if st.Len() != 3 {
		t.Fatalf("remote chunks = %d, want 3 (replaced file's chunk must be freed)", st.Len())
	}
	buf := make([]byte, 10)
	if n, err := c.ReadAt(context.Background(), fi, buf, 0); err != nil || string(buf[:n]) != "0123456789" {
		t.Fatalf("content after rename: %q %v", buf[:n], err)
	}
}

func TestRenameDirectory(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "a/x", "1")
	put(t, c, "a/b/y", "2")
	_ = c.Mkdir("a/empty")
	if err := c.Rename("a", "z"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"z/x", "z/b/y"} {
		if _, err := c.Stat(n); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if isDir, _, err := c.Kind("z/empty"); err != nil || !isDir {
		t.Fatalf("empty dir not moved: %v %v", isDir, err)
	}
	if _, _, err := c.Kind("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old dir remains: %v", err)
	}
}

func TestRenameErrors(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "d/f", "1")
	put(t, c, "g", "2")
	cases := []struct {
		from, to string
		want     error
	}{
		{"ghost", "x", ErrNotFound},
		{"ghost", "ghost", ErrNotFound},
		{"d", "d/sub", ErrInvalidName}, // into itself
		{"g", "d", ErrIsDir},           // file onto directory
		{"d", "g", ErrNotDir},          // directory onto file
		{"g", "g/x", ErrNotDir},        // below a file
		{"", "x", ErrInvalidName},
	}
	for _, tc := range cases {
		if err := c.Rename(tc.from, tc.to); !errors.Is(err, tc.want) {
			t.Errorf("Rename(%q,%q) = %v, want %v", tc.from, tc.to, err, tc.want)
		}
	}
	if err := c.Rename("g", "g"); err != nil {
		t.Fatalf("rename to self: %v", err)
	}
}

func TestDeleteDirectoryRefused(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "d/f", "1")
	if err := c.DeleteFile(context.Background(), "d"); !errors.Is(err, ErrIsDir) {
		t.Fatalf("delete dir: %v", err)
	}
}

func TestAutoPersistOnMutations(t *testing.T) {
	st := newFlaky()
	c := NewFileController(4, st)
	idx := t.TempDir() + "/i.json"
	c.SetIndexPath(idx)
	put(t, c, "a", "1")
	_ = c.Mkdir("d")
	_ = c.Rename("a", "d/a")
	c2 := NewFileController(4, st)
	if err := c2.LoadIndex(idx); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Stat("d/a"); err != nil {
		t.Fatalf("mutations not persisted: %v", err)
	}
}
