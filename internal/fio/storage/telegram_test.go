package storage

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "123456:SECRET-TOKEN"

// fakeTelegram is a minimal in-memory Bot API.
type fakeTelegram struct {
	mu        sync.Mutex
	files     map[string][]byte // file_id -> data
	msgs      map[int64]string  // message_id -> file_id
	nextID    int64
	limitNext int32 // number of upcoming calls answered with 429
	failNext  int32 // number of upcoming calls answered with 500
	calls     int32
	chatSeen  string
}

func newFake() *fakeTelegram {
	return &fakeTelegram{files: map[string][]byte{}, msgs: map[int64]string{}}
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt32(&f.calls, 1)
	if atomic.AddInt32(&f.limitNext, -1) >= 0 {
		reply(w, 429, map[string]any{"ok": false, "error_code": 429, "description": "Too Many Requests",
			"parameters": map[string]any{"retry_after": 1}})
		return
	}
	atomic.StoreInt32(&f.limitNext, 0)
	if atomic.AddInt32(&f.failNext, -1) >= 0 {
		reply(w, 500, map[string]any{"ok": false})
		return
	}
	atomic.StoreInt32(&f.failNext, 0)

	if !strings.HasPrefix(r.URL.Path, "/bot"+testToken+"/") && !strings.HasPrefix(r.URL.Path, "/file/bot"+testToken+"/") {
		reply(w, 401, map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized " + testToken})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/sendDocument"):
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			reply(w, 400, map[string]any{"ok": false, "description": err.Error()})
			return
		}
		f.chatSeen = r.FormValue("chat_id")
		file, _, _ := r.FormFile("document")
		data, _ := io.ReadAll(file)
		f.nextID++
		fid := "FID" + string(rune('A'+f.nextID))
		f.files[fid] = data
		f.msgs[f.nextID] = fid
		reply(w, 200, map[string]any{"ok": true, "result": map[string]any{
			"message_id": f.nextID, "document": map[string]any{"file_id": fid}}})
	case strings.HasSuffix(r.URL.Path, "/getFile"):
		_ = r.ParseForm()
		fid := r.FormValue("file_id")
		if _, ok := f.files[fid]; !ok {
			reply(w, 400, map[string]any{"ok": false, "error_code": 400, "description": "wrong file_id"})
			return
		}
		reply(w, 200, map[string]any{"ok": true, "result": map[string]any{"file_path": "docs/" + fid}})
	case strings.HasPrefix(r.URL.Path, "/file/bot"):
		fid := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		data, ok := f.files[fid]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	case strings.HasSuffix(r.URL.Path, "/deleteMessage"):
		_ = r.ParseForm()
		var id int64
		for k, v := range f.msgs {
			if r.FormValue("message_id") == strconv.FormatInt(k, 10) {
				id, _ = k, v
			}
		}
		if id == 0 {
			reply(w, 400, map[string]any{"ok": false, "error_code": 400, "description": "message to delete not found"})
			return
		}
		delete(f.files, f.msgs[id])
		delete(f.msgs, id)
		reply(w, 200, map[string]any{"ok": true, "result": true})
	default:
		http.NotFound(w, r)
	}
}

func newTestStorage(t *testing.T, f *fakeTelegram) *TelegramStorage {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := NewTelegramStorage(TelegramConfig{Token: testToken, ChatID: "-100123", APIBase: srv.URL,
		MinInterval: time.Millisecond, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTelegramRoundTrip(t *testing.T) {
	f := newFake()
	s := newTestStorage(t, f)
	ctx := context.Background()
	ref, err := s.UploadChunk(ctx, "c1", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if ref.Hash != "5d41402abc4b2a76b9719d911017c592" || ref.Size != 5 {
		t.Fatalf("ref %+v", ref)
	}
	if f.chatSeen != "-100123" {
		t.Fatalf("chat = %q", f.chatSeen)
	}
	rc, err := s.DownloadChunk(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if b, _ := io.ReadAll(rc); string(b) != "hello" {
		t.Fatalf("got %q", b)
	}
	if err := s.DeleteChunk(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if len(f.files) != 0 {
		t.Fatal("file not deleted")
	}
	if err := s.DeleteChunk(ctx, ref); err == nil {
		t.Fatal("second delete should fail")
	}
}

func TestTelegramRetriesAfter429(t *testing.T) {
	f := newFake()
	f.limitNext = 1
	s := newTestStorage(t, f)
	start := time.Now()
	if _, err := s.UploadChunk(context.Background(), "c", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 900*time.Millisecond {
		t.Fatalf("retry_after=1 not honoured, took %v", time.Since(start))
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d", f.calls)
	}
}

func TestTelegramRetriesOn5xx(t *testing.T) {
	f := newFake()
	f.failNext = 1
	s := newTestStorage(t, f)
	if _, err := s.UploadChunk(context.Background(), "c", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d", f.calls)
	}
}

func TestTelegramGivesUp(t *testing.T) {
	f := newFake()
	f.failNext = 100
	s := newTestStorage(t, f)
	s.cfg.MaxRetries = 1
	if _, err := s.UploadChunk(context.Background(), "c", strings.NewReader("x")); err == nil {
		t.Fatal("expected error")
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d, want 2", f.calls)
	}
}

func TestTelegramTokenNeverInErrors(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	s, _ := NewTelegramStorage(TelegramConfig{Token: testToken, ChatID: "1", APIBase: srv.URL, MinInterval: time.Millisecond})
	s.cfg.Token = testToken
	// server echoes the token in its description for bad paths
	s.cfg.APIBase = srv.URL + "/wrongprefix"
	_, err := s.UploadChunk(context.Background(), "c", strings.NewReader("x"))
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("token leaked: %v", err)
	}
	// connection errors embed the URL; they must be redacted as well
	dead := httptest.NewServer(http.NotFoundHandler())
	base := dead.URL
	dead.Close()
	s2, _ := NewTelegramStorage(TelegramConfig{Token: testToken, ChatID: "1", APIBase: base, MinInterval: time.Millisecond, MaxRetries: 1})
	_, err = s2.UploadChunk(context.Background(), "c", strings.NewReader("x"))
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("bad error: %v", err)
	}
}

func TestTelegramContextCancelDuringRateLimit(t *testing.T) {
	f := newFake()
	f.limitNext = 100
	s := newTestStorage(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.UploadChunk(ctx, "c", strings.NewReader("x")); err == nil {
		t.Fatal("expected error")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("cancel not respected while waiting for retry_after")
	}
}

func TestTelegramRejectsOversizedChunk(t *testing.T) {
	s := newTestStorage(t, newFake())
	big := io.LimitReader(zeroReader{}, MaxTelegramChunkSize+10)
	if _, err := s.UploadChunk(context.Background(), "c", big); err == nil {
		t.Fatal("expected size error")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestTelegramInvalidRef(t *testing.T) {
	s := newTestStorage(t, newFake())
	for _, id := range []string{"", "abc", "x:y", ":f", "1:"} {
		if _, err := s.DownloadChunk(context.Background(), ChunkRef{ID: id}); err == nil {
			t.Errorf("DownloadChunk(%q) expected error", id)
		}
		if err := s.DeleteChunk(context.Background(), ChunkRef{ID: id}); err == nil {
			t.Errorf("DeleteChunk(%q) expected error", id)
		}
	}
}

func TestTelegramConfigValidation(t *testing.T) {
	if _, err := NewTelegramStorage(TelegramConfig{}); err == nil {
		t.Fatal("expected error")
	}
	t.Setenv("TAAS_TG_TOKEN", "")
	t.Setenv("TAAS_TG_CHAT_ID", "")
	if _, err := TelegramConfigFromEnv(); err == nil {
		t.Fatal("expected env error")
	}
	t.Setenv("TAAS_TG_TOKEN", "t")
	t.Setenv("TAAS_TG_CHAT_ID", "c")
	cfg, err := TelegramConfigFromEnv()
	if err != nil || cfg.Token != "t" || cfg.ChatID != "c" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestLimiterSpacing(t *testing.T) {
	l := newLimiter(50 * time.Millisecond)
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 95*time.Millisecond {
		t.Fatalf("3 calls took only %v", d)
	}
}
