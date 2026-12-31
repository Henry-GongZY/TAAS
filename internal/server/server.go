package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio"
)

// Options configures the HTTP API and static asset server.
type Options struct {
	WebDir    string // optional directory containing the built frontend (e.g. web/dist)
	ChunkSize int64
	Encrypt   bool
	HasKey    bool
	Demo      bool
	Backend   string // "mtproto", "bot-api", or "demo"
	ChatID    string // target chat/channel ID or "me"
}

// Server exposes FileController operations as a JSON REST API and optionally
// serves the compiled frontend assets.
type Server struct {
	ctrl *fio.FileController
	opts Options
	mux  *http.ServeMux
}

// New constructs a Server ready to be passed to http.ListenAndServe or httptest.
func New(ctrl *fio.FileController, opts Options) *Server {
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = fio.DefaultChunkSize
	}
	s := &Server{
		ctrl: ctrl,
		opts: opts,
		mux:  http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/files", s.handleList)
	s.mux.HandleFunc("GET /api/files/info", s.handleInfo)
	s.mux.HandleFunc("POST /api/files/upload", s.handleUpload)
	s.mux.HandleFunc("GET /api/files/download", s.handleDownload)
	s.mux.HandleFunc("DELETE /api/files", s.handleDelete)
	s.mux.HandleFunc("POST /api/dirs", s.handleMkdir)
	s.mux.HandleFunc("POST /api/rename", s.handleRename)
	s.mux.HandleFunc("/", s.handleStatic)
}

type statusResponse struct {
	FileCount      int    `json:"fileCount"`
	TotalSize      int64  `json:"totalSize"`
	ChunkCount     int    `json:"chunkCount"`
	EncryptedFiles int    `json:"encryptedFiles"`
	ChunkSize      int64  `json:"chunkSize"`
	EncryptNew     bool   `json:"encryptNew"`
	HasKey         bool   `json:"hasKey"`
	Demo           bool   `json:"demo"`
	Backend        string `json:"backend,omitempty"`
	ChatID         string `json:"chatId,omitempty"`
}

type entryResponse struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"isDir"`
	Size       int64     `json:"size"`
	ModTime    time.Time `json:"modTime"`
	ChunkCount int       `json:"chunkCount"`
	Encrypted  bool      `json:"encrypted"`
}

type chunkResponse struct {
	Index int    `json:"index"`
	Size  int64  `json:"size"`
	Hash  string `json:"hash"`
	ID    string `json:"id"`
	Enc   string `json:"enc,omitempty"`
}

type fileInfoResponse struct {
	Name      string          `json:"name"`
	Path      string          `json:"path"`
	Size      int64           `json:"size"`
	ModTime   time.Time       `json:"modTime"`
	Encrypted bool            `json:"encrypted"`
	Chunks    []chunkResponse `json:"chunks"`
}

func isEncrypted(fi *fio.FileInfo) bool {
	for _, ch := range fi.Chunks {
		if ch.Ref.Enc != "" {
			return true
		}
	}
	return false
}

func joinClean(dir, name string) string {
	return strings.Trim(path.Clean("/"+dir+"/"+name), "/")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, fio.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, fio.ErrExists):
		code = http.StatusConflict
	case errors.Is(err, fio.ErrNotEmpty):
		code = http.StatusConflict
	case errors.Is(err, fio.ErrIsDir), errors.Is(err, fio.ErrNotDir), errors.Is(err, fio.ErrInvalidName):
		code = http.StatusBadRequest
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	files := s.ctrl.List()
	resp := statusResponse{
		FileCount:  len(files),
		ChunkSize:  s.opts.ChunkSize,
		EncryptNew: s.opts.Encrypt,
		HasKey:     s.opts.HasKey,
		Demo:       s.opts.Demo,
		Backend:    s.opts.Backend,
		ChatID:     s.opts.ChatID,
	}
	for _, fi := range files {
		resp.TotalSize += fi.Size
		resp.ChunkCount += len(fi.Chunks)
		if isEncrypted(fi) {
			resp.EncryptedFiles++
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	dir := strings.Trim(path.Clean("/"+r.URL.Query().Get("dir")), "/")
	entries, err := s.ctrl.ListDir(dir)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]entryResponse, 0, len(entries))
	for _, e := range entries {
		item := entryResponse{
			Name:  e.Name,
			Path:  joinClean(dir, e.Name),
			IsDir: e.IsDir,
		}
		if e.Info != nil {
			item.Size = e.Info.Size
			item.ModTime = e.Info.ModTime
			item.ChunkCount = len(e.Info.Chunks)
			item.Encrypted = isEncrypted(e.Info)
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dir":     dir,
		"entries": out,
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	fi, err := s.ctrl.Stat(p)
	if err != nil {
		writeError(w, err)
		return
	}
	chunks := make([]chunkResponse, 0, len(fi.Chunks))
	for _, ch := range fi.Chunks {
		chunks = append(chunks, chunkResponse{
			Index: ch.Index,
			Size:  ch.Size,
			Hash:  ch.Hash,
			ID:    ch.Ref.ID,
			Enc:   ch.Ref.Enc,
		})
	}
	writeJSON(w, http.StatusOK, fileInfoResponse{
		Name:      path.Base(fi.Name),
		Path:      fi.Name,
		Size:      fi.Size,
		ModTime:   fi.ModTime,
		Encrypted: isEncrypted(fi),
		Chunks:    chunks,
	})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid multipart form: %v", err)})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer file.Close()

	dir := r.FormValue("dir")
	name := path.Base(header.Filename)
	if custom := r.FormValue("name"); custom != "" {
		name = path.Base(custom)
	}
	remote := joinClean(dir, name)
	fi, err := s.ctrl.UploadReader(r.Context(), remote, file, time.Now())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, entryResponse{
		Name:       path.Base(fi.Name),
		Path:       fi.Name,
		IsDir:      false,
		Size:       fi.Size,
		ModTime:    fi.ModTime,
		ChunkCount: len(fi.Chunks),
		Encrypted:  isEncrypted(fi),
	})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	fi, release, err := s.ctrl.BeginRead(p)
	if err != nil {
		writeError(w, err)
		return
	}
	defer release()
	base := path.Base(fi.Name)
	ctype := mime.TypeByExtension(filepath.Ext(base))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size, 10))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base}))

	if r.Method == http.MethodHead || fi.Size == 0 {
		return
	}
	buf := make([]byte, min(fi.Size, 1<<20))
	for off := int64(0); off < fi.Size; {
		n, rerr := s.ctrl.ReadAt(r.Context(), fi, buf, off)
		if rerr != nil || n == 0 {
			if off == 0 {
				w.Header().Del("Content-Length")
				w.Header().Del("Content-Disposition")
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to read file data"})
				return
			}
			// Headers are committed. Abort instead of completing a truncated download.
			panic(http.ErrAbortHandler)
		}
		if _, werr := w.Write(buf[:n]); werr != nil {
			return
		}
		off += int64(n)
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	isDir, _, err := s.ctrl.Kind(p)
	if err != nil {
		writeError(w, err)
		return
	}
	if isDir {
		err = s.ctrl.Rmdir(p)
	} else {
		err = s.ctrl.DeleteFile(r.Context(), p)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := s.ctrl.Mkdir(body.Path); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": strings.Trim(path.Clean("/"+body.Path), "/")})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := s.ctrl.Rename(body.From, body.To); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"from": strings.Trim(path.Clean("/"+body.From), "/"),
		"to":   strings.Trim(path.Clean("/"+body.To), "/"),
	})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if s.opts.WebDir == "" {
		http.NotFound(w, r)
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	target := filepath.Join(s.opts.WebDir, filepath.FromSlash(clean))
	if st, err := os.Stat(target); err == nil && !st.IsDir() {
		http.ServeFile(w, r, target)
		return
	}
	// SPA fallback to index.html for client-side routes
	index := filepath.Join(s.opts.WebDir, "index.html")
	if _, err := os.Stat(index); err == nil {
		http.ServeFile(w, r, index)
		return
	}
	http.NotFound(w, r)
}
