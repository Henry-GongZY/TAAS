package fio

import (
	"os"
	"path/filepath"
	"testing"
)

func makeTmpTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("world!"), 0644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestNewDirTreeFromPath(t *testing.T) {
	dt, err := NewDirTreeFromPath(makeTmpTree(t))
	if err != nil {
		t.Fatal(err)
	}
	if !dt.Root.IsDir || len(dt.Root.Children) != 2 {
		t.Fatalf("unexpected root: %+v", dt.Root)
	}
}

func TestJsonRoundTrip(t *testing.T) {
	dt, err := NewDirTreeFromPath(makeTmpTree(t))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "tree.json")
	if err := dt.SaveToJson(out); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFromJson(out)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Root.Name != dt.Root.Name || len(loaded.Root.Children) != len(dt.Root.Children) {
		t.Fatalf("round trip mismatch: %+v vs %+v", loaded.Root, dt.Root)
	}
}

func TestLoadFromJsonErrors(t *testing.T) {
	if _, err := LoadFromJson(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected error for missing file")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{not json"), 0644)
	if _, err := LoadFromJson(bad); err == nil {
		t.Fatal("expected error for invalid json")
	}
}
