package pkg

import (
	"os"
	"path/filepath"
	"testing"
)

const helloMD5 = "5d41402abc4b2a76b9719d911017c592"

func TestGetFileMD5Buffer(t *testing.T) {
	got, err := GetFileMD5([]byte("hello"), BUFFER)
	if err != nil || got != helloMD5 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestGetFileMD5Path(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(p, []byte("hello"), 0644)
	got, err := GetFileMD5(p, PATH)
	if err != nil || got != helloMD5 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestGetFileMD5Errors(t *testing.T) {
	if _, err := GetFileMD5(123, PATH); err == nil {
		t.Fatal("expected type error")
	}
	if _, err := GetFileMD5("x", BUFFER); err == nil {
		t.Fatal("expected type error")
	}
	if _, err := GetFileMD5("x", 99); err == nil {
		t.Fatal("expected mode error")
	}
	if _, err := GetFileMD5("/no/such/file", PATH); err == nil {
		t.Fatal("expected open error")
	}
}
