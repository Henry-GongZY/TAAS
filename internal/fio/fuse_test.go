package fio

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"github.com/hanwen/go-fuse/v2/fuse"
)

func newTestRoot() *Node {
	return NewRoot(&DirTree{Root: FileInfo{
		Name: "root", IsDir: true,
		Children: []FileInfo{
			{Name: "a.txt", Size: 5},
			{Name: "sub", IsDir: true},
		},
	}}, nil)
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

func TestReadViaController(t *testing.T) {
	ctrl := NewFileController(4, storage.NewMockRemoteStorage())
	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("0123456789"), 0644); err != nil {
		t.Fatal(err)
	}
	fi, err := ctrl.UploadFile(context.Background(), src, "f")
	if err != nil {
		t.Fatal(err)
	}
	file := &Node{info: fi, ctrl: ctrl}
	buf := make([]byte, 6)
	res, errno := file.Read(context.Background(), nil, buf, 3)
	if errno != 0 {
		t.Fatal(errno)
	}
	if data, _ := res.Bytes(buf); string(data) != "345678" {
		t.Fatalf("got %q", data)
	}
	res, _ = file.Read(context.Background(), nil, buf, 100)
	if data, _ := res.Bytes(buf); len(data) != 0 {
		t.Fatalf("expected EOF, got %q", data)
	}
}

func TestReadWithoutControllerIsEIO(t *testing.T) {
	root := newTestRoot()
	file := &Node{info: &root.info.Children[0]}
	if _, errno := file.Read(context.Background(), nil, make([]byte, 4), 0); errno != syscall.EIO {
		t.Fatalf("errno = %v", errno)
	}
}

func TestReadDirIsEISDIR(t *testing.T) {
	if _, errno := newTestRoot().Read(context.Background(), nil, make([]byte, 4), 0); errno != syscall.EISDIR {
		t.Fatalf("errno = %v", errno)
	}
}
