package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio"
	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
)

func newTestServer(t *testing.T, webDir string) (*Server, *fio.FileController) {
	t.Helper()
	mock := storage.NewMockRemoteStorage()
	c := fio.NewFileController(4, mock)
	s := New(c, Options{WebDir: webDir, ChunkSize: 4, Encrypt: false, HasKey: false, Backend: "mtproto", ChatID: "me"})
	return s, c
}

func TestStatusAndCRUD(t *testing.T) {
	s, _ := newTestServer(t, "")
	ts := httptest.NewServer(s)
	defer ts.Close()

	// Create directory
	res, err := http.Post(ts.URL+"/api/dirs", "application/json", strings.NewReader(`{"path":"docs"}`))
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("mkdir: %v %v", res, err)
	}
	res.Body.Close()

	// Upload file into docs
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("dir", "docs")
	fw, _ := mw.CreateFormFile("file", "note.txt")
	_, _ = fw.Write([]byte("hello taas!"))
	_ = mw.Close()

	res, err = http.Post(ts.URL+"/api/files/upload", mw.FormDataContentType(), &body)
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %v %v", res, err)
	}
	res.Body.Close()

	// Status
	res, err = http.Get(ts.URL + "/api/status")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("status: %v %v", res, err)
	}
	var st statusResponse
	_ = json.NewDecoder(res.Body).Decode(&st)
	res.Body.Close()
	if st.FileCount != 1 || st.TotalSize != 11 || st.ChunkCount != 3 || st.Backend != "mtproto" || st.ChatID != "me" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// List dir
	res, err = http.Get(ts.URL + "/api/files?dir=docs")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("list: %v %v", res, err)
	}
	var list struct {
		Entries []entryResponse `json:"entries"`
	}
	_ = json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list.Entries) != 1 || list.Entries[0].Name != "note.txt" || list.Entries[0].ChunkCount != 3 {
		t.Fatalf("unexpected list: %+v", list.Entries)
	}

	// File info
	res, err = http.Get(ts.URL + "/api/files/info?path=docs/note.txt")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("info: %v %v", res, err)
	}
	var info fileInfoResponse
	_ = json.NewDecoder(res.Body).Decode(&info)
	res.Body.Close()
	if len(info.Chunks) != 3 || info.Size != 11 {
		t.Fatalf("unexpected info: %+v", info)
	}

	// Download
	res, err = http.Get(ts.URL + "/api/files/download?path=docs/note.txt")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("download: %v %v", res, err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(data) != "hello taas!" {
		t.Fatalf("downloaded %q", data)
	}

	// Rename
	res, err = http.Post(ts.URL+"/api/rename", "application/json", strings.NewReader(`{"from":"docs/note.txt","to":"docs/renamed.txt"}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("rename: %v %v", res, err)
	}
	res.Body.Close()

	// Delete file then directory
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/files?path=docs/renamed.txt", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("delete file: %v %v", res, err)
	}
	res.Body.Close()

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/files?path=docs", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("delete dir: %v %v", res, err)
	}
	res.Body.Close()
}

func TestStaticSPAFallbackAndErrors(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>ok</html>"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1)"), 0644)
	s, c := newTestServer(t, dir)
	_, _ = c.UploadReader(context.Background(), "a.txt", strings.NewReader("hi"), time.Now())

	ts := httptest.NewServer(s)
	defer ts.Close()

	// Asset served directly
	res, err := http.Get(ts.URL + "/app.js")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("static asset: %v %v", res, err)
	}
	res.Body.Close()

	// SPA route falls back to index.html
	res, err = http.Get(ts.URL + "/settings")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("spa fallback: %v %v", res, err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), "ok") {
		t.Fatalf("unexpected fallback body: %q", b)
	}

	// Missing API route returns 404 JSON
	res, err = http.Get(ts.URL + "/api/missing")
	if err != nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("api 404: %v %v", res, err)
	}
	res.Body.Close()
}

func TestDownloadBackendFailureAndHead(t *testing.T) {
	store := storage.NewMockRemoteStorage()
	c := fio.NewFileController(4, store)
	s := New(c, Options{})
	ctx := context.Background()
	fi, err := c.UploadReader(ctx, "lost", strings.NewReader("abcdef"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteChunk(ctx, fi.Chunks[0].Ref); err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]int{"HEAD": 200, "GET": 502} {
		rr := httptest.NewRecorder()
		s.ServeHTTP(rr, httptest.NewRequest(method, "/api/files/download?path=lost", nil))
		if rr.Code != want {
			t.Errorf("%s: got %d", method, rr.Code)
		}
		if method == "GET" && rr.Header().Get("Content-Disposition") != "" {
			t.Error("error offered as file")
		}
		if method == "HEAD" && (rr.Body.Len() != 0 || rr.Header().Get("Content-Length") != "6") {
			t.Error("invalid HEAD")
		}
	}
}
