package fio

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIndexPersistence(t *testing.T) {
	ctx := context.Background()
	st := newFlaky()
	c := NewFileController(4, st)
	if _, err := c.UploadFile(ctx, writeTmp(t, "0123456789"), "docs/a.txt"); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(t.TempDir(), "sub", "index.json")
	if err := c.SaveIndex(idx); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(idx); st.Mode().Perm() != 0600 {
			t.Fatalf("index mode = %o", st.Mode().Perm())
		}
	}
	// a fresh controller sharing the same remote store can read the file back
	c2 := NewFileController(4, st)
	if err := c2.LoadIndex(idx); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := c2.DownloadFile(ctx, "docs/a.txt", out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "0123456789" {
		t.Fatalf("got %q", b)
	}
}

func TestLoadIndexMissingAndCorrupt(t *testing.T) {
	c := NewFileController(4, newFlaky())
	if err := c.LoadIndex(filepath.Join(t.TempDir(), "none.json")); err != nil {
		t.Fatalf("missing index must be empty, got %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{oops"), 0600)
	if err := c.LoadIndex(bad); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestTreeNestsDirectories(t *testing.T) {
	ctx := context.Background()
	c := NewFileController(4, newFlaky())
	for _, n := range []string{"a.txt", "docs/b.txt", "docs/deep/c.txt", "docs/a.txt"} {
		if _, err := c.UploadFile(ctx, writeTmp(t, "x"), n); err != nil {
			t.Fatal(err)
		}
	}
	root := c.Tree().Root
	if len(root.Children) != 2 {
		t.Fatalf("root children = %d", len(root.Children))
	}
	docs := childByName(&root, "docs")
	if docs == nil || !docs.IsDir || len(docs.Children) != 3 {
		t.Fatalf("docs = %+v", docs)
	}
	deep := childByName(docs, "deep")
	if deep == nil || childByName(deep, "c.txt") == nil {
		t.Fatal("nested file missing")
	}
	if f := childByName(&root, "a.txt"); f == nil || f.IsDir || len(f.Chunks) != 1 {
		t.Fatalf("a.txt = %+v", f)
	}
}

func TestTreeSkipsPathConflicts(t *testing.T) {
	ctx := context.Background()
	c := NewFileController(4, newFlaky())
	_, _ = c.UploadFile(ctx, writeTmp(t, "x"), "a")
	_, _ = c.UploadFile(ctx, writeTmp(t, "x"), "a/b") // "a" is already a file
	root := c.Tree().Root
	if len(root.Children) != 1 || root.Children[0].IsDir {
		t.Fatalf("unexpected tree: %+v", root.Children)
	}
}

func TestListSorted(t *testing.T) {
	ctx := context.Background()
	c := NewFileController(4, newFlaky())
	for _, n := range []string{"b", "a", "c"} {
		_, _ = c.UploadFile(ctx, writeTmp(t, "x"), n)
	}
	l := c.List()
	if len(l) != 3 || l[0].Name != "a" || l[2].Name != "c" {
		t.Fatalf("list = %+v", l)
	}
}

func TestInvalidIndexKeepsLiveState(t *testing.T) {
	c := NewFileController(4, newFlaky())
	put(t, c, "original", "abc")
	for _, entry := range []string{"null", `{"name":"x","size":4}`, `{"name":"x","size":1,"chunks":[{"size":2}]}`, `{"name":"x","size":-1}`} {
		if err := c.LoadIndex(writeTmp(t, `{"files":{"x":`+entry+`}}`)); err == nil {
			t.Errorf("accepted %s", entry)
		}
		if _, err := c.Stat("original"); err != nil {
			t.Fatal(err)
		}
	}
}
