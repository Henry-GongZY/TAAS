package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"github.com/spf13/pflag"
)

// resetFlags restores every persistent flag to its default; cobra keeps flag
// state (including "Changed") between Execute calls in one process.
func resetFlags() {
	RootCmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	})
	for _, c := range RootCmd.Commands() {
		c.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
	}
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	resetFlags()
	var out bytes.Buffer
	RootCmd.SetOut(&out)
	RootCmd.SetErr(&out)
	RootCmd.SetArgs(args)
	err := RootCmd.Execute()
	return out.String(), err
}

// env installs a fake environment for the duration of the test.
func env(t *testing.T, kv map[string]string) {
	t.Helper()
	old := getenv
	getenv = func(k string) string { return kv[k] }
	t.Cleanup(func() { getenv = old })
}

type testEnv struct {
	dir  string
	mock *storage.MockRemoteStorage
	base []string // flags every invocation needs
}

func setup(t *testing.T) *testEnv {
	t.Helper()
	env(t, nil)
	mock := storage.NewMockRemoteStorage()
	old := newStorage
	newStorage = func() (storage.RemoteStorage, error) { return mock, nil }
	t.Cleanup(func() { newStorage = old })
	dir := t.TempDir()
	return &testEnv{dir: dir, mock: mock, base: []string{
		"--index", filepath.Join(dir, "idx.json"),
		"--config", filepath.Join(dir, "config.json"),
		"--chunk-size", "4",
	}}
}

func (e *testEnv) run(t *testing.T, extra ...string) (string, error) {
	t.Helper()
	return run(t, append(append([]string{}, e.base...), extra...)...)
}

func (e *testEnv) write(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(e.dir, name)
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

// remoteChunk returns the raw bytes and Enc marker the remote holds for the first chunk of name.
func (e *testEnv) remoteChunk(t *testing.T, name string) ([]byte, string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, "idx.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Files map[string]struct {
			Chunks []struct {
				Ref storage.ChunkRef `json:"ref"`
			} `json:"chunks"`
		} `json:"files"`
	}
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatal(err)
	}
	ref := idx.Files[name].Chunks[0].Ref
	// ask the mock for the raw stored bytes, bypassing the encryption layer
	rc, err := e.mock.DownloadChunk(context.Background(), storage.ChunkRef{ID: ref.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(rc)
	return b.Bytes(), ref.Enc
}

func TestPutLsGetRm(t *testing.T) {
	e := setup(t)
	src := e.write(t, "hello.txt", "hello world")

	out, err := e.run(t, "put", src)
	if err != nil || !strings.Contains(out, "3 chunks") || strings.Contains(out, "encrypted") {
		t.Fatalf("put: %q %v", out, err)
	}
	out, err = e.run(t, "ls")
	if err != nil || !strings.Contains(out, "hello.txt") || !strings.Contains(out, "11") {
		t.Fatalf("ls: %q %v", out, err)
	}
	dst := filepath.Join(e.dir, "copy.txt")
	if _, err := e.run(t, "get", "hello.txt", dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "hello world" {
		t.Fatalf("got %q", b)
	}
	if _, err := e.run(t, "rm", "hello.txt"); err != nil {
		t.Fatal(err)
	}
	if e.mock.Len() != 0 {
		t.Fatalf("remote chunks left: %d", e.mock.Len())
	}
	out, _ = e.run(t, "ls")
	if strings.Contains(out, "hello.txt") {
		t.Fatalf("file still listed: %q", out)
	}
}

func TestMissingCredentialsFailCleanly(t *testing.T) {
	env(t, nil)
	t.Setenv("TAAS_TG_TOKEN", "")
	t.Setenv("TAAS_TG_CHAT_ID", "")
	d := t.TempDir()
	_, err := run(t, "--index", filepath.Join(d, "i.json"), "--config", filepath.Join(d, "c.json"), "ls")
	if err == nil || !strings.Contains(err.Error(), "TAAS_TG_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestGetUnknownFile(t *testing.T) {
	e := setup(t)
	if _, err := e.run(t, "get", "nope", filepath.Join(e.dir, "o")); err == nil {
		t.Fatal("expected error")
	}
}

func TestKeygen(t *testing.T) {
	e := setup(t)
	kp := filepath.Join(e.dir, "sub", "key")
	out, err := run(t, "keygen", kp)
	if err != nil || !strings.Contains(out, "BACK IT UP") {
		t.Fatalf("keygen: %q %v", out, err)
	}
	if st, err := os.Stat(kp); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatalf("key file: %v %v", st, err)
	}
	before, _ := os.ReadFile(kp)
	if _, err := run(t, "keygen", kp); err == nil {
		t.Fatal("keygen must refuse to overwrite an existing key")
	}
	if after, _ := os.ReadFile(kp); !bytes.Equal(before, after) {
		t.Fatal("existing key was changed")
	}
}

func TestEncryptedPutGetViaFlags(t *testing.T) {
	e := setup(t)
	kp := filepath.Join(e.dir, "key")
	if _, err := run(t, "keygen", kp); err != nil {
		t.Fatal(err)
	}
	src := e.write(t, "secret.txt", "top secret payload")

	out, err := e.run(t, "--encrypt", "--key-file", kp, "put", src)
	if err != nil || !strings.Contains(out, "encrypted") {
		t.Fatalf("put: %q %v", out, err)
	}
	raw, enc := e.remoteChunk(t, "secret.txt")
	if enc != storage.EncAESGCMv1 || bytes.Contains(raw, []byte("top ")) {
		t.Fatalf("remote not encrypted: enc=%q raw=%q", enc, raw)
	}
	dst := filepath.Join(e.dir, "out.txt")
	if _, err := e.run(t, "--key-file", kp, "get", "secret.txt", dst); err != nil { // key but encryption flag off
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "top secret payload" {
		t.Fatalf("got %q", b)
	}
}

func TestEncryptedFileWithoutKeyGivesClearError(t *testing.T) {
	e := setup(t)
	kp := filepath.Join(e.dir, "key")
	_, _ = run(t, "keygen", kp)
	src := e.write(t, "s.txt", "payload!")
	if _, err := e.run(t, "--encrypt", "--key-file", kp, "put", src); err != nil {
		t.Fatal(err)
	}
	_, err := e.run(t, "get", "s.txt", filepath.Join(e.dir, "o"))
	if err == nil || !strings.Contains(err.Error(), "no encryption key") {
		t.Fatalf("err = %v", err)
	}
}

func TestEncryptionControlledByConfigFileAndOverriddenByFlag(t *testing.T) {
	e := setup(t)
	kp := filepath.Join(e.dir, "key")
	_, _ = run(t, "keygen", kp)
	cfg, _ := json.Marshal(Config{Encrypt: true, KeyFile: kp})
	if err := os.WriteFile(filepath.Join(e.dir, "config.json"), cfg, 0644); err != nil {
		t.Fatal(err)
	}
	a := e.write(t, "a.txt", "aaaaaaaa")
	b := e.write(t, "b.txt", "bbbbbbbb")

	if _, err := e.run(t, "put", a); err != nil { // enabled purely by the config file
		t.Fatal(err)
	}
	if _, enc := e.remoteChunk(t, "a.txt"); enc != storage.EncAESGCMv1 {
		t.Fatalf("config file did not enable encryption (enc=%q)", enc)
	}
	if _, err := e.run(t, "--encrypt=false", "put", b); err != nil { // flag wins over the file
		t.Fatal(err)
	}
	if raw, enc := e.remoteChunk(t, "b.txt"); enc != "" || string(raw) != "bbbb" {
		t.Fatalf("flag override failed: enc=%q raw=%q", enc, raw)
	}
	// a plaintext file and an encrypted file coexist and both read back
	for name, want := range map[string]string{"a.txt": "aaaaaaaa", "b.txt": "bbbbbbbb"} {
		dst := filepath.Join(e.dir, "o-"+name)
		if _, err := e.run(t, "get", name, dst); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(dst); string(got) != want {
			t.Fatalf("%s = %q", name, got)
		}
	}
}

func TestEncryptionControlledByEnvironment(t *testing.T) {
	e := setup(t)
	kp := filepath.Join(e.dir, "key")
	_, _ = run(t, "keygen", kp)
	env(t, map[string]string{envEncrypt: "true", envKeyFile: kp})
	src := e.write(t, "e.txt", "envdata!")
	if _, err := e.run(t, "put", src); err != nil {
		t.Fatal(err)
	}
	if _, enc := e.remoteChunk(t, "e.txt"); enc != storage.EncAESGCMv1 {
		t.Fatalf("env did not enable encryption (enc=%q)", enc)
	}
}

func TestEnabledWithoutKeyFailsBeforeUploading(t *testing.T) {
	e := setup(t)
	env(t, map[string]string{"HOME": e.dir}) // default key path points at an empty dir
	t.Setenv("HOME", e.dir)
	src := e.write(t, "x.txt", "xxxx")
	_, err := e.run(t, "--encrypt", "put", src)
	if err == nil || !strings.Contains(err.Error(), "taas keygen") {
		t.Fatalf("err = %v", err)
	}
	if e.mock.Len() != 0 {
		t.Fatal("nothing may be uploaded when the key is missing")
	}
}

func TestResolveCrypto(t *testing.T) {
	dir := t.TempDir()
	kp := filepath.Join(dir, "key")
	key, _ := storage.GenerateKey()
	if err := storage.WriteKeyFile(kp, key); err != nil {
		t.Fatal(err)
	}
	bt, bf := true, false
	envMap := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

	cases := []struct {
		name    string
		cfg     Config
		env     map[string]string
		ov      overrides
		wantEnc bool
		wantKey bool
		wantErr string
	}{
		{name: "defaults: off, no key"},
		{name: "file enables", cfg: Config{Encrypt: true, KeyFile: kp}, wantEnc: true, wantKey: true},
		{name: "env disables file", cfg: Config{Encrypt: true, KeyFile: kp}, env: map[string]string{envEncrypt: "0"}, wantKey: true},
		{name: "flag beats env", cfg: Config{}, env: map[string]string{envEncrypt: "0", envKeyFile: kp}, ov: overrides{encrypt: &bt}, wantEnc: true, wantKey: true},
		{name: "flag off beats file", cfg: Config{Encrypt: true, KeyFile: kp}, ov: overrides{encrypt: &bf}, wantKey: true},
		{name: "off with key file keeps key for reading", cfg: Config{KeyFile: kp}, wantKey: true},
		{name: "key file flag beats file", cfg: Config{KeyFile: "/nonexistent"}, ov: overrides{keyFile: strPtr(kp)}, wantKey: true},
		{name: "bad bool", env: map[string]string{envEncrypt: "maybe"}, wantErr: "invalid boolean"},
		{name: "bad hex key", env: map[string]string{envKeyHex: "abc"}, wantErr: "hex characters"},
		{name: "missing key file", cfg: Config{KeyFile: filepath.Join(dir, "nope")}, wantErr: "load key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveCrypto(tc.cfg, envMap(tc.env), tc.ov)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Encrypt != tc.wantEnc || (got.Key != nil) != tc.wantKey {
				t.Fatalf("got enc=%v key=%v, want enc=%v key=%v", got.Encrypt, got.Key != nil, tc.wantEnc, tc.wantKey)
			}
		})
	}

	t.Run("key from env hex", func(t *testing.T) {
		got, err := resolveCrypto(Config{Encrypt: true}, envMap(map[string]string{envKeyHex: bytesToHex(key)}), overrides{})
		if err != nil || !bytes.Equal(got.Key, key) || !got.Encrypt {
			t.Fatalf("%+v %v", got, err)
		}
	})
}

func strPtr(s string) *string { return &s }

func bytesToHex(b []byte) string {
	const h = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, h[c>>4], h[c&15])
	}
	return string(out)
}

func TestLoadConfigFile(t *testing.T) {
	d := t.TempDir()
	if c, err := loadConfigFile(filepath.Join(d, "none.json")); err != nil || c.Encrypt {
		t.Fatalf("missing file: %+v %v", c, err)
	}
	p := filepath.Join(d, "c.json")
	_ = os.WriteFile(p, []byte(`{"encrypt": true, "key_file": "/k"}`), 0644)
	if c, err := loadConfigFile(p); err != nil || !c.Encrypt || c.KeyFile != "/k" {
		t.Fatalf("%+v %v", c, err)
	}
	_ = os.WriteFile(p, []byte(`{"encrpyt": true}`), 0644) // typo must not silently disable encryption
	if _, err := loadConfigFile(p); err == nil {
		t.Fatal("unknown field must be rejected")
	}
	_ = os.WriteFile(p, []byte(`{not json`), 0644)
	if _, err := loadConfigFile(p); err == nil {
		t.Fatal("invalid json must be rejected")
	}
}

func TestIndexLockLifecycle(t *testing.T) {
	e := setup(t)
	lock, err := lockIndex(e.base[1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(t, "put", e.write(t, "data", "abc")); err == nil || !strings.Contains(err.Error(), "cannot lock index") {
		t.Errorf("concurrent access: %v", err)
	}
	lock.Close()
	for i := 0; i < 2; i++ {
		if _, err := e.run(t, "put", filepath.Join(e.dir, "data")); err != nil {
			t.Fatal(err)
		}
	}
}
