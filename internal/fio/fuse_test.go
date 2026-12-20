package fio

import (
	"context"
	"syscall"
	"testing"

	"github.com/hanwen/go-fuse/v2/fuse"
)

func newTestRoot() *Node {
	return NewRoot(&DirTree{Root: FileInfo{
		Name: "root", IsDir: true,
		Children: []FileInfo{
			{Name: "a.txt", Size: 5},
			{Name: "sub", IsDir: true},
		},
	}})
}

func TestGetattrModes(t *testing.T) {
	root := newTestRoot()
	var out fuse.AttrOut
	if errno := root.Getattr(context.Background(), nil, &out); errno != 0 {
		t.Fatal(errno)
	}
	if out.Mode != syscall.S_IFDIR|0755 {
		t.Fatalf("dir mode = %o", out.Mode)
	}
	file := &Node{info: &root.info.Children[0]}
	if errno := file.Getattr(context.Background(), nil, &out); errno != 0 {
		t.Fatal(errno)
	}
	if out.Mode != syscall.S_IFREG|0644 || out.Size != 5 {
		t.Fatalf("file mode=%o size=%d", out.Mode, out.Size)
	}
}

func TestReaddir(t *testing.T) {
	ds, errno := newTestRoot().Readdir(context.Background())
	if errno != 0 {
		t.Fatal(errno)
	}
	n := 0
	for ds.HasNext() {
		if _, e := ds.Next(); e != 0 {
			t.Fatal(e)
		}
		n++
	}
	if n != 2 {
		t.Fatalf("entries = %d", n)
	}
}

func TestReaddirOnFile(t *testing.T) {
	root := newTestRoot()
	file := &Node{info: &root.info.Children[0]}
	if _, errno := file.Readdir(context.Background()); errno != syscall.ENOTDIR {
		t.Fatalf("errno = %v", errno)
	}
}

func TestOpenReadOnly(t *testing.T) {
	root := newTestRoot()
	file := &Node{info: &root.info.Children[0]}
	ctx := context.Background()
	if _, _, e := file.Open(ctx, syscall.O_RDONLY); e != 0 {
		t.Fatalf("rdonly open: %v", e)
	}
	if _, _, e := file.Open(ctx, syscall.O_WRONLY); e != syscall.EROFS {
		t.Fatalf("wronly open: %v", e)
	}
	if _, _, e := file.Open(ctx, syscall.O_RDWR); e != syscall.EROFS {
		t.Fatalf("rdwr open: %v", e)
	}
	dir := &Node{info: &root.info.Children[1]}
	if _, _, e := dir.Open(ctx, syscall.O_RDONLY); e != syscall.EISDIR {
		t.Fatalf("dir open: %v", e)
	}
}

func TestRead(t *testing.T) {
	root := newTestRoot()
	file := &Node{info: &root.info.Children[0]}
	buf := make([]byte, 4)
	res, errno := file.Read(context.Background(), nil, buf, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	data, _ := res.Bytes(buf)
	if string(data) != "This" {
		t.Fatalf("got %q", data)
	}
	res, _ = file.Read(context.Background(), nil, buf, 1<<20)
	if data, _ := res.Bytes(buf); len(data) != 0 {
		t.Fatalf("expected EOF, got %q", data)
	}
}
