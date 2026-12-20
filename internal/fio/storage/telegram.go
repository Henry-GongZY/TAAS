package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultTelegramAPI = "https://api.telegram.org"
	// MaxTelegramChunkSize is the largest chunk the standard Bot API lets us
	// download again (getFile is limited to 20MB).
	MaxTelegramChunkSize int64 = 20 * 1024 * 1024
	// DefaultMinInterval spaces requests out: Telegram allows roughly 20
	// messages per minute into the same group, so we stay below that.
	DefaultMinInterval = 3100 * time.Millisecond

	maxErrBody = 512
)

// TelegramConfig configures TelegramStorage.
type TelegramConfig struct {
	Token       string        // bot token, never logged
	ChatID      string        // private group/channel used as the chunk store
	APIBase     string        // defaults to https://api.telegram.org
	MinInterval time.Duration // minimum gap between API calls; 0 selects DefaultMinInterval
	MaxRetries  int           // retries for 429/5xx; 0 selects 5
	HTTPClient  *http.Client
}

// TelegramConfigFromEnv reads TAAS_TG_TOKEN and TAAS_TG_CHAT_ID.
func TelegramConfigFromEnv() (TelegramConfig, error) {
	cfg := TelegramConfig{
		Token:  os.Getenv("TAAS_TG_TOKEN"),
		ChatID: os.Getenv("TAAS_TG_CHAT_ID"),
	}
	if cfg.Token == "" || cfg.ChatID == "" {
		return cfg, errors.New("TAAS_TG_TOKEN and TAAS_TG_CHAT_ID must be set")
	}
	return cfg, nil
}

// TelegramStorage stores chunks as documents in a Telegram chat via the Bot API.
// It serialises requests through a rate limiter and honours retry_after on 429.
type TelegramStorage struct {
	cfg     TelegramConfig
	client  *http.Client
	limiter *limiter
}

var _ RemoteStorage = (*TelegramStorage)(nil)

// NewTelegramStorage validates cfg and returns a ready storage.
func NewTelegramStorage(cfg TelegramConfig) (*TelegramStorage, error) {
	if cfg.Token == "" || cfg.ChatID == "" {
		return nil, errors.New("telegram: token and chat id are required")
	}
	if cfg.APIBase == "" {
		cfg.APIBase = defaultTelegramAPI
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.MinInterval == 0 {
		cfg.MinInterval = DefaultMinInterval
	}
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = 5
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	return &TelegramStorage{cfg: cfg, client: client, limiter: newLimiter(cfg.MinInterval)}, nil
}

// limiter enforces a minimum interval between calls.
type limiter struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
}

func newLimiter(d time.Duration) *limiter { return &limiter{interval: d} }

func (l *limiter) wait(ctx context.Context) error {
	l.mu.Lock()
	now := time.Now()
	at := l.next
	if at.Before(now) {
		at = now
	}
	l.next = at.Add(l.interval)
	l.mu.Unlock()
	return sleepCtx(ctx, time.Until(at))
}

// delay pushes the next allowed call back (used when the server says retry_after).
func (l *limiter) delay(d time.Duration) {
	l.mu.Lock()
	if t := time.Now().Add(d); t.After(l.next) {
		l.next = t
	}
	l.mu.Unlock()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type tgResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// redact removes the bot token from any text that might reach logs or errors.
func (s *TelegramStorage) redact(text string) string {
	return strings.ReplaceAll(text, s.cfg.Token, "<token>")
}

func (s *TelegramStorage) methodURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", s.cfg.APIBase, s.cfg.Token, method)
}

// call performs one Bot API method with rate limiting and retries.
// newBody is invoked per attempt because request bodies can only be read once.
func (s *TelegramStorage) call(ctx context.Context, method string, newBody func() (io.Reader, string)) (json.RawMessage, error) {
	var lastErr error
	for attempt := 0; attempt <= s.cfg.MaxRetries; attempt++ {
		if err := s.limiter.wait(ctx); err != nil {
			return nil, err
		}
		body, ctype := newBody()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.methodURL(method), body)
		if err != nil {
			return nil, errors.New(s.redact(err.Error()))
		}
		req.Header.Set("Content-Type", ctype)
		resp, err := s.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = errors.New(s.redact(err.Error()))
			if serr := sleepCtx(ctx, backoff(attempt)); serr != nil {
				return nil, serr
			}
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = errors.New(s.redact(rerr.Error()))
			continue
		}
		var tr tgResponse
		_ = json.Unmarshal(raw, &tr)
		switch {
		case resp.StatusCode == http.StatusOK && tr.OK:
			return tr.Result, nil
		case resp.StatusCode == http.StatusTooManyRequests:
			wait := time.Duration(tr.Parameters.RetryAfter) * time.Second
			if wait <= 0 {
				wait = backoff(attempt)
			}
			s.limiter.delay(wait)
			lastErr = fmt.Errorf("telegram %s: rate limited, retry_after=%ds", method, tr.Parameters.RetryAfter)
		case resp.StatusCode >= 500:
			lastErr = fmt.Errorf("telegram %s: server error %d", method, resp.StatusCode)
			if serr := sleepCtx(ctx, backoff(attempt)); serr != nil {
				return nil, serr
			}
		default: // 4xx other than 429 are not retryable
			desc := tr.Description
			if desc == "" {
				desc = string(truncate(raw, maxErrBody))
			}
			return nil, fmt.Errorf("telegram %s: %d %s", method, resp.StatusCode, s.redact(desc))
		}
	}
	return nil, fmt.Errorf("telegram %s: giving up after %d retries: %w", method, s.cfg.MaxRetries, lastErr)
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<uint(attempt)) * 500 * time.Millisecond
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

func truncate(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// encodeRef packs the Telegram identifiers into ChunkRef.ID as "<message_id>:<file_id>".
func encodeRef(messageID int64, fileID string) string {
	return strconv.FormatInt(messageID, 10) + ":" + fileID
}

func decodeRef(id string) (int64, string, error) {
	i := strings.IndexByte(id, ':')
	if i <= 0 || i == len(id)-1 {
		return 0, "", fmt.Errorf("invalid telegram chunk ref %q", id)
	}
	mid, err := strconv.ParseInt(id[:i], 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("invalid telegram chunk ref %q", id)
	}
	return mid, id[i+1:], nil
}

// UploadChunk sends the chunk as a document to the configured chat.
func (s *TelegramStorage) UploadChunk(ctx context.Context, chunkName string, chunkData io.Reader) (ChunkRef, error) {
	data, err := io.ReadAll(io.LimitReader(chunkData, MaxTelegramChunkSize+1))
	if err != nil {
		return ChunkRef{}, err
	}
	if int64(len(data)) > MaxTelegramChunkSize {
		return ChunkRef{}, fmt.Errorf("telegram: chunk exceeds %d bytes", MaxTelegramChunkSize)
	}
	sum := md5.Sum(data)
	hash := hex.EncodeToString(sum[:])

	newBody := func() (io.Reader, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("chat_id", s.cfg.ChatID)
		_ = mw.WriteField("disable_notification", "true")
		fw, _ := mw.CreateFormFile("document", chunkName+".bin")
		_, _ = fw.Write(data)
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}
	res, err := s.call(ctx, "sendDocument", newBody)
	if err != nil {
		return ChunkRef{}, err
	}
	var msg struct {
		MessageID int64 `json:"message_id"`
		Document  struct {
			FileID string `json:"file_id"`
		} `json:"document"`
	}
	if err := json.Unmarshal(res, &msg); err != nil || msg.MessageID == 0 || msg.Document.FileID == "" {
		return ChunkRef{}, errors.New("telegram sendDocument: unexpected response")
	}
	return ChunkRef{ID: encodeRef(msg.MessageID, msg.Document.FileID), Size: int64(len(data)), Hash: hash}, nil
}

func formBody(vals url.Values) func() (io.Reader, string) {
	return func() (io.Reader, string) {
		return strings.NewReader(vals.Encode()), "application/x-www-form-urlencoded"
	}
}

// DownloadChunk resolves the file path with getFile and streams the content.
func (s *TelegramStorage) DownloadChunk(ctx context.Context, ref ChunkRef) (io.ReadCloser, error) {
	_, fileID, err := decodeRef(ref.ID)
	if err != nil {
		return nil, err
	}
	res, err := s.call(ctx, "getFile", formBody(url.Values{"file_id": {fileID}}))
	if err != nil {
		return nil, err
	}
	var f struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(res, &f); err != nil || f.FilePath == "" {
		return nil, errors.New("telegram getFile: unexpected response")
	}
	if err := s.limiter.wait(ctx); err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/file/bot%s/%s", s.cfg.APIBase, s.cfg.Token, f.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errors.New(s.redact(err.Error()))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New(s.redact(err.Error()))
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("telegram file download: status %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// DeleteChunk removes the message that holds the chunk.
func (s *TelegramStorage) DeleteChunk(ctx context.Context, ref ChunkRef) error {
	mid, _, err := decodeRef(ref.ID)
	if err != nil {
		return err
	}
	_, err = s.call(ctx, "deleteMessage", formBody(url.Values{
		"chat_id":    {s.cfg.ChatID},
		"message_id": {strconv.FormatInt(mid, 10)},
	}))
	return err
}
