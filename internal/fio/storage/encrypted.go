package storage

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
)

const (
	// EncAESGCMv1 identifies the on-wire format: magic | nonce | ciphertext+tag.
	EncAESGCMv1 = "aes256gcm-v1"
	// KeySize is the required key length in bytes (AES-256).
	KeySize = 32

	encMagic    = "TAS1"
	nonceSize   = 12
	gcmTagSize  = 16
	encOverhead = len(encMagic) + nonceSize + gcmTagSize
)

var (
	// ErrKeyRequired is returned when an encrypted chunk is read without a key.
	ErrKeyRequired = errors.New("chunk is encrypted but no encryption key is configured")
	// ErrDecrypt is returned when a chunk fails authentication: wrong key or tampered data.
	ErrDecrypt = errors.New("decryption failed (wrong key or corrupted data)")
)

// EncryptedStorage is a RemoteStorage decorator that encrypts chunks before
// they reach the inner storage (e.g. Telegram), so the remote only holds ciphertext.
//
// Each chunk gets a fresh random 96-bit nonce under AES-256-GCM. Chunks written
// without encryption (or before it was enabled) stay readable, and encrypted
// chunks stay readable after encryption is disabled as long as the key is
// still supplied.
type EncryptedStorage struct {
	inner      RemoteStorage
	aead       cipher.AEAD // nil when no key is available
	encryptNew bool
}

var _ RemoteStorage = (*EncryptedStorage)(nil)

// NewEncryptedStorage wraps inner. key may be nil (no decryption possible);
// encryptNew selects whether new chunks are encrypted and requires a key.
func NewEncryptedStorage(inner RemoteStorage, key []byte, encryptNew bool) (*EncryptedStorage, error) {
	e := &EncryptedStorage{inner: inner, encryptNew: encryptNew}
	if key != nil {
		if len(key) != KeySize {
			return nil, fmt.Errorf("encryption key must be %d bytes, got %d", KeySize, len(key))
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		if e.aead, err = cipher.NewGCM(block); err != nil {
			return nil, err
		}
	}
	if encryptNew && e.aead == nil {
		return nil, errors.New("encryption enabled but no key provided")
	}
	return e, nil
}

// Encrypting reports whether new chunks are encrypted.
func (e *EncryptedStorage) Encrypting() bool { return e.encryptNew }

func (e *EncryptedStorage) UploadChunk(ctx context.Context, chunkName string, chunkData io.Reader) (ChunkRef, error) {
	if !e.encryptNew {
		return e.inner.UploadChunk(ctx, chunkName, chunkData)
	}
	plain, err := io.ReadAll(chunkData)
	if err != nil {
		return ChunkRef{}, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return ChunkRef{}, err
	}
	out := make([]byte, 0, encOverhead+len(plain))
	out = append(out, encMagic...)
	out = append(out, nonce...)
	out = e.aead.Seal(out, nonce, plain, []byte(encMagic))

	ref, err := e.inner.UploadChunk(ctx, chunkName, bytes.NewReader(out))
	if err != nil {
		return ChunkRef{}, err
	}
	sum := md5.Sum(plain)
	return ChunkRef{ID: ref.ID, Size: int64(len(plain)), Hash: hex.EncodeToString(sum[:]), Enc: EncAESGCMv1}, nil
}

func (e *EncryptedStorage) DownloadChunk(ctx context.Context, ref ChunkRef) (io.ReadCloser, error) {
	if ref.Enc == "" {
		return e.inner.DownloadChunk(ctx, ref)
	}
	if ref.Enc != EncAESGCMv1 {
		return nil, fmt.Errorf("unsupported chunk encryption %q", ref.Enc)
	}
	if e.aead == nil {
		return nil, ErrKeyRequired
	}
	rc, err := e.inner.DownloadChunk(ctx, ChunkRef{ID: ref.ID, Size: ref.Size + int64(encOverhead)})
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	blob, err := io.ReadAll(io.LimitReader(rc, ref.Size+int64(encOverhead)+1))
	if err != nil {
		return nil, err
	}
	if len(blob) < encOverhead || string(blob[:len(encMagic)]) != encMagic {
		return nil, ErrDecrypt
	}
	nonce := blob[len(encMagic) : len(encMagic)+nonceSize]
	plain, err := e.aead.Open(nil, nonce, blob[len(encMagic)+nonceSize:], []byte(encMagic))
	if err != nil {
		return nil, ErrDecrypt
	}
	return io.NopCloser(bytes.NewReader(plain)), nil
}

func (e *EncryptedStorage) DeleteChunk(ctx context.Context, ref ChunkRef) error {
	return e.inner.DeleteChunk(ctx, ref)
}

// Close closes the underlying storage if it implements io.Closer.
func (e *EncryptedStorage) Close() error {
	if c, ok := e.inner.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// GenerateKey returns a fresh random key.
func GenerateKey() ([]byte, error) {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, nil
}

// ParseKey decodes a hex-encoded key (64 hex characters).
func ParseKey(s string) ([]byte, error) {
	k, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != KeySize {
		return nil, fmt.Errorf("encryption key must be %d hex characters", KeySize*2)
	}
	return k, nil
}

// WriteKeyFile stores key hex-encoded with mode 0600. It refuses to overwrite
// an existing file: losing a key means losing the data it protects.
func WriteKeyFile(path string, key []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// LoadKeyFile reads a key written by WriteKeyFile. Like ssh, it rejects files
// readable by group or others.
func LoadKeyFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("key file %s is accessible by other users (mode %o); run: chmod 600 %s", path, st.Mode().Perm(), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseKey(string(data))
}
