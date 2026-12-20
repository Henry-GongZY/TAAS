package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func md5hex(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) }

func newEnc(t *testing.T, key []byte, on bool) (*EncryptedStorage, *MockRemoteStorage) {
	t.Helper()
	m := NewMockRemoteStorage()
	e, err := NewEncryptedStorage(m, key, on)
	if err != nil {
		t.Fatal(err)
	}
	return e, m
}

func readAll(t *testing.T, rc io.ReadCloser, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	return b
}

func TestEncryptedRoundTripAndRemoteIsCiphertext(t *testing.T) {
	ctx := context.Background()
	e, m := newEnc(t, testKey(1), true)
	secret := []byte("very secret telegram data")
	ref, err := e.UploadChunk(ctx, "c", bytes.NewReader(secret))
	if err != nil {
		t.Fatal(err)
	}
	if ref.Enc != EncAESGCMv1 || ref.Size != int64(len(secret)) || ref.Hash != md5hex(secret) {
		t.Fatalf("ref = %+v", ref)
	}
	raw := m.chunks[ref.ID]
	if bytes.Contains(raw, secret) || bytes.Contains(raw, []byte("secret")) {
		t.Fatal("plaintext visible in remote storage")
	}
	if len(raw) != len(secret)+encOverhead {
		t.Fatalf("remote size %d, want %d", len(raw), len(secret)+encOverhead)
	}
	rc, err := e.DownloadChunk(ctx, ref)
	if got := readAll(t, rc, err); !bytes.Equal(got, secret) {
		t.Fatalf("got %q", got)
	}
}

func TestEncryptedNoncesAreFresh(t *testing.T) {
	ctx := context.Background()
	e, m := newEnc(t, testKey(1), true)
	a, _ := e.UploadChunk(ctx, "a", strings.NewReader("same"))
	b, _ := e.UploadChunk(ctx, "b", strings.NewReader("same"))
	if bytes.Equal(m.chunks[a.ID], m.chunks[b.ID]) {
		t.Fatal("identical plaintext produced identical ciphertext (nonce reuse)")
	}
}

func TestEncryptedWrongKeyAndTampering(t *testing.T) {
	ctx := context.Background()
	e, m := newEnc(t, testKey(1), true)
	ref, _ := e.UploadChunk(ctx, "c", strings.NewReader("payload"))

	other, err := NewEncryptedStorage(m, testKey(2), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.DownloadChunk(ctx, ref); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key: %v", err)
	}
	for _, pos := range []int{0, len(encMagic), len(encMagic) + nonceSize, len(m.chunks[ref.ID]) - 1} {
		raw := append([]byte(nil), m.chunks[ref.ID]...)
		raw[pos] ^= 1
		m.chunks[ref.ID] = raw
		if _, err := e.DownloadChunk(ctx, ref); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("tamper at %d: %v", pos, err)
		}
		raw[pos] ^= 1 // restore
	}
	m.chunks[ref.ID] = m.chunks[ref.ID][:5] // truncated
	if _, err := e.DownloadChunk(ctx, ref); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("truncated: %v", err)
	}
}

func TestEncryptionToggle(t *testing.T) {
	ctx := context.Background()
	m := NewMockRemoteStorage()
	key := testKey(7)

	plainStore, _ := NewEncryptedStorage(m, nil, false) // encryption off, no key
	plainRef, err := plainStore.UploadChunk(ctx, "p", strings.NewReader("plain"))
	if err != nil || plainRef.Enc != "" {
		t.Fatalf("plain upload: %+v %v", plainRef, err)
	}

	encStore, _ := NewEncryptedStorage(m, key, true)
	encRef, _ := encStore.UploadChunk(ctx, "e", strings.NewReader("cipher"))

	// encryption on: legacy plaintext chunks stay readable
	rc, err := encStore.DownloadChunk(ctx, plainRef)
	if got := readAll(t, rc, err); string(got) != "plain" {
		t.Fatalf("legacy chunk: %q", got)
	}
	// encryption switched off but key kept: old encrypted chunks stay readable, new ones are plain
	offWithKey, _ := NewEncryptedStorage(m, key, false)
	rc, err = offWithKey.DownloadChunk(ctx, encRef)
	if got := readAll(t, rc, err); string(got) != "cipher" {
		t.Fatalf("encrypted chunk with encryption off: %q", got)
	}
	if r, _ := offWithKey.UploadChunk(ctx, "n", strings.NewReader("x")); r.Enc != "" {
		t.Fatal("new chunk must be plaintext when encryption is off")
	}
	// no key at all: reading an encrypted chunk must fail with a clear error
	if _, err := plainStore.DownloadChunk(ctx, encRef); !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("no key: %v", err)
	}
}

func TestEncryptedConstructorValidation(t *testing.T) {
	m := NewMockRemoteStorage()
	if _, err := NewEncryptedStorage(m, nil, true); err == nil {
		t.Fatal("enabled without key must fail")
	}
	if _, err := NewEncryptedStorage(m, []byte("short"), false); err == nil {
		t.Fatal("short key must fail")
	}
}

func TestEncryptedUnknownSchemeAndDelete(t *testing.T) {
	ctx := context.Background()
	e, m := newEnc(t, testKey(1), true)
	if _, err := e.DownloadChunk(ctx, ChunkRef{ID: "x", Enc: "rot13"}); err == nil {
		t.Fatal("unknown scheme must fail")
	}
	ref, _ := e.UploadChunk(ctx, "c", strings.NewReader("x"))
	if err := e.DeleteChunk(ctx, ref); err != nil || m.Len() != 0 {
		t.Fatalf("delete: %v len=%d", err, m.Len())
	}
}

func TestEncryptedEmptyChunk(t *testing.T) {
	ctx := context.Background()
	e, _ := newEnc(t, testKey(1), true)
	ref, err := e.UploadChunk(ctx, "c", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := e.DownloadChunk(ctx, ref)
	if got := readAll(t, rc, err); len(got) != 0 {
		t.Fatalf("got %q", got)
	}
}

func TestKeyHelpers(t *testing.T) {
	k, err := GenerateKey()
	if err != nil || len(k) != KeySize {
		t.Fatal(err)
	}
	k2, _ := GenerateKey()
	if bytes.Equal(k, k2) {
		t.Fatal("keys must be random")
	}
	if got, err := ParseKey(" " + hex.EncodeToString(k) + "\n"); err != nil || !bytes.Equal(got, k) {
		t.Fatalf("parse: %v", err)
	}
	for _, bad := range []string{"", "zz", strings.Repeat("a", 63), strings.Repeat("a", 66)} {
		if _, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) must fail", bad)
		}
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "key")
	k, _ := GenerateKey()
	if err := WriteKeyFile(p, k); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0600 {
			t.Fatalf("mode %o", st.Mode().Perm())
		}
	}
	if got, err := LoadKeyFile(p); err != nil || !bytes.Equal(got, k) {
		t.Fatalf("load: %v", err)
	}
	if err := WriteKeyFile(p, testKey(9)); err == nil {
		t.Fatal("must refuse to overwrite an existing key")
	}
	if got, _ := LoadKeyFile(p); !bytes.Equal(got, k) {
		t.Fatal("existing key was modified")
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(p, 0644)
		if _, err := LoadKeyFile(p); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("permissive key file accepted: %v", err)
		}
	}
	if _, err := LoadKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing key file must fail")
	}
}
