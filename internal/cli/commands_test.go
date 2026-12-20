package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	RootCmd.SetOut(&out)
	RootCmd.SetErr(&out)
	RootCmd.SetArgs(args)
	err := RootCmd.Execute()
	return out.String(), err
}

func TestPutLsGetRm(t *testing.T) {
	mock := storage.NewMockRemoteStorage()
	old := newStorage
	newStorage = func() (storage.RemoteStorage, error) { return mock, nil }
	defer func() { newStorage = old }()

	dir := t.TempDir()
	idx := filepath.Join(dir, "idx.json")
	src := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(src, []byte("hello world"), 0644); err != nil {
		t.Fatal(err)
	}
	base := []string{"--index", idx, "--chunk-size", "4"}

	out, err := run(t, append(base, "put", src)...)
	if err != nil || !strings.Contains(out, "3 chunks") {
		t.Fatalf("put: %q %v", out, err)
	}
	out, err = run(t, append(base, "ls")...)
	if err != nil || !strings.Contains(out, "hello.txt") || !strings.Contains(out, "11") {
		t.Fatalf("ls: %q %v", out, err)
	}
	dst := filepath.Join(dir, "copy.txt")
	if _, err := run(t, append(base, "get", "hello.txt", dst)...); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "hello world" {
		t.Fatalf("got %q", b)
	}
	if _, err := run(t, append(base, "rm", "hello.txt")...); err != nil {
		t.Fatal(err)
	}
	if mock.Len() != 0 {
		t.Fatalf("remote chunks left: %d", mock.Len())
	}
	out, _ = run(t, append(base, "ls")...)
	if strings.Contains(out, "hello.txt") {
		t.Fatalf("file still listed: %q", out)
	}
}

func TestMissingCredentialsFailCleanly(t *testing.T) {
	t.Setenv("TAAS_TG_TOKEN", "")
	t.Setenv("TAAS_TG_CHAT_ID", "")
	idx := filepath.Join(t.TempDir(), "idx.json")
	if _, err := run(t, "--index", idx, "ls"); err == nil || !strings.Contains(err.Error(), "TAAS_TG_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestGetUnknownFile(t *testing.T) {
	old := newStorage
	newStorage = func() (storage.RemoteStorage, error) { return storage.NewMockRemoteStorage(), nil }
	defer func() { newStorage = old }()
	d := t.TempDir()
	if _, err := run(t, "--index", filepath.Join(d, "i.json"), "get", "nope", filepath.Join(d, "o")); err == nil {
		t.Fatal("expected error")
	}
}
