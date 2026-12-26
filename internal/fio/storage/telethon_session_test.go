package storage

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tgerr"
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

func TestMTProtoCloseIdempotent(t *testing.T) {
	key := bytes.Repeat([]byte{0x22}, 256)
	p := createTestTelethonSession(t, 2, "149.154.167.51", 443, key)
	st, err := NewMTProtoStorage(MTProtoConfig{
		SessionFile: p,
		AppID:       12345,
		AppHash:     "0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func startMockConnectProxy(t *testing.T, wantAuth, responseLine string, extraPayload []byte) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				reqLine, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if !strings.HasPrefix(reqLine, "CONNECT target:443 HTTP/1.1") {
					_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\n\r\n")
					return
				}
				var gotAuth string
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if line == "\r\n" || line == "\n" {
						break
					}
					if strings.HasPrefix(strings.ToLower(line), "proxy-authorization:") {
						gotAuth = strings.TrimSpace(line[len("proxy-authorization:"):])
					}
				}
				if wantAuth != "" && gotAuth != wantAuth {
					_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
					return
				}
				_, _ = io.WriteString(conn, responseLine+"\r\n\r\n")
				if !strings.Contains(responseLine, "200") {
					return
				}
				if len(extraPayload) > 0 {
					_, _ = conn.Write(extraPayload)
				}
				_, _ = io.Copy(conn, br)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestMakeProxyDialerHTTPConnect(t *testing.T) {
	// Success without auth, with extra pre-buffered bytes to exercise bufferedConn.
	addr := startMockConnectProxy(t, "", "HTTP/1.1 200 Connection Established", []byte("PRE:"))
	dial, err := makeProxyDialer("http://" + addr)
	if err != nil {
		t.Fatalf("makeProxyDialer: %v", err)
	}
	conn, err := dial(context.Background(), "tcp", "target:443")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := make([]byte, len("PRE:hello"))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "PRE:hello" {
		t.Fatalf("got %q, want %q", string(got), "PRE:hello")
	}

	// Success with Basic auth.
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
	authAddr := startMockConnectProxy(t, wantAuth, "HTTP/1.1 200 Connection Established", nil)
	authDial, err := makeProxyDialer("http://user:pass@" + authAddr)
	if err != nil {
		t.Fatalf("makeProxyDialer auth: %v", err)
	}
	aconn, err := authDial(context.Background(), "tcp", "target:443")
	if err != nil {
		t.Fatalf("dial auth: %v", err)
	}
	_ = aconn.Close()

	// Auth failure (407).
	badAuthDial, err := makeProxyDialer("http://wrong:creds@" + authAddr)
	if err != nil {
		t.Fatalf("makeProxyDialer bad auth: %v", err)
	}
	if _, err := badAuthDial(context.Background(), "tcp", "target:443"); err == nil || !strings.Contains(err.Error(), "407") {
		t.Fatalf("expected 407 error, got %v", err)
	}

	// Upstream error (502).
	errAddr := startMockConnectProxy(t, "", "HTTP/1.1 502 Bad Gateway", nil)
	errDial, err := makeProxyDialer("http://" + errAddr)
	if err != nil {
		t.Fatalf("makeProxyDialer 502: %v", err)
	}
	if _, err := errDial(context.Background(), "tcp", "target:443"); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("expected 502 error, got %v", err)
	}

	// Invalid scheme.
	if _, err := makeProxyDialer("ftp://127.0.0.1:21"); err == nil || !strings.Contains(err.Error(), "unsupported scheme") {
		t.Fatalf("expected unsupported scheme error, got %v", err)
	}
}

func TestFloodWaitMiddleware(t *testing.T) {
	// Retry once on FLOOD_WAIT_1 and succeed.
	calls := 0
	next := telegram.InvokeFunc(func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		calls++
		if calls == 1 {
			return tgerr.New(420, "FLOOD_WAIT_1")
		}
		return nil
	})
	inv := floodWaitMiddleware(2).Handle(next)
	if err := inv.Invoke(context.Background(), nil, nil); err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}

	// Context canceled during FLOOD_WAIT.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	alwaysWait := telegram.InvokeFunc(func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		return tgerr.New(420, "FLOOD_WAIT_5")
	})
	invCancel := floodWaitMiddleware(3).Handle(alwaysWait)
	if err := invCancel.Invoke(ctx, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// Giving up after maxRetries (0 retries = 1 call).
	attempts := 0
	onceFail := telegram.InvokeFunc(func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		attempts++
		return tgerr.New(420, "FLOOD_WAIT_1")
	})
	invNoRetry := floodWaitMiddleware(0).Handle(onceFail)
	if err := invNoRetry.Invoke(context.Background(), nil, nil); err == nil {
		t.Fatal("expected flood wait error when maxRetries=0")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}
