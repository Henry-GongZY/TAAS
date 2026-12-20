package storage

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func createTestTelethonSession(t *testing.T, dcID int, addr string, port int, authKey []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.session")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stmts := []string{
		`CREATE TABLE version (version integer primary key)`,
		`CREATE TABLE sessions (dc_id integer primary key, server_address text, port integer, auth_key blob, takeout_id integer)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO sessions (dc_id, server_address, port, auth_key, takeout_id) VALUES (?, ?, ?, ?, 0)`,
		dcID, addr, port, authKey,
	); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadTelethonSession(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 256)
	p := createTestTelethonSession(t, 2, "149.154.167.51", 443, key)
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	data, err := LoadTelethonSession(p)
	if err != nil {
		t.Fatalf("LoadTelethonSession: %v", err)
	}
	if data.DC != 2 {
		t.Fatalf("dc = %d, want 2", data.DC)
	}
	if data.Addr != "149.154.167.51:443" {
		t.Fatalf("addr = %q, want 149.154.167.51:443", data.Addr)
	}
	if !bytes.Equal(data.AuthKey, key) {
		t.Fatal("auth key mismatch")
	}
	if len(data.AuthKeyID) != 8 {
		t.Fatalf("auth key id len = %d, want 8", len(data.AuthKeyID))
	}

	mem, err := loadSessionIntoMemory(context.Background(), p)
	if err != nil {
		t.Fatalf("loadSessionIntoMemory: %v", err)
	}
	raw, err := mem.LoadSession(context.Background())
	if err != nil || len(raw) == 0 {
		t.Fatalf("memory session load failed: len=%d err=%v", len(raw), err)
	}

	after, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("source session file was modified")
	}
}

func TestLoadTelethonSessionValidation(t *testing.T) {
	if _, err := LoadTelethonSession(""); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, err := LoadTelethonSession(filepath.Join(t.TempDir(), "missing.session")); err == nil {
		t.Fatal("expected error for missing file")
	}
	badKey := createTestTelethonSession(t, 2, "149.154.167.51", 443, []byte("short"))
	if _, err := LoadTelethonSession(badKey); err == nil {
		t.Fatal("expected error for short auth_key")
	}
	badDC := createTestTelethonSession(t, 0, "149.154.167.51", 443, bytes.Repeat([]byte{1}, 256))
	if _, err := LoadTelethonSession(badDC); err == nil {
		t.Fatal("expected error for invalid dc_id")
	}
}

func TestMTProtoRefAndConfig(t *testing.T) {
	ref := encodeMTProtoRef(12345)
	if ref != "mtproto:12345" {
		t.Fatalf("ref = %q", ref)
	}
	id, err := decodeMTProtoRef(ref)
	if err != nil || id != 12345 {
		t.Fatalf("decode = %d, %v", id, err)
	}
	for _, bad := range []string{"", "12345", "mtproto:", "mtproto:0", "mtproto:-1", "mtproto:abc"} {
		if _, err := decodeMTProtoRef(bad); err == nil {
			t.Errorf("decodeMTProtoRef(%q) must fail", bad)
		}
	}

	if err := (MTProtoConfig{}).Validate(); err == nil {
		t.Fatal("empty config must fail validation")
	}
	key := bytes.Repeat([]byte{0x11}, 256)
	p := createTestTelethonSession(t, 5, "91.108.56.100", 443, key)
	st, err := NewMTProtoStorage(MTProtoConfig{
		SessionFile: p,
		AppID:       12345,
		AppHash:     "0123456789abcdef",
	})
	if err != nil || st == nil {
		t.Fatalf("NewMTProtoStorage: %v", err)
	}
}
