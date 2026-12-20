package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"golang.org/x/net/proxy"
)

const (
	// MaxMTProtoChunkSize is the practical per-chunk ceiling for MTProto user
	// accounts (standard Telegram limit is 2 GB; Premium is 4 GB).
	MaxMTProtoChunkSize int64 = 2000 * 1024 * 1024

	// mtprotoRefPrefix marks ChunkRef.ID values owned by MTProtoStorage.
	mtprotoRefPrefix = "mtproto:"
)

// MTProtoConfig configures MTProtoStorage using a Telethon .session file.
type MTProtoConfig struct {
	SessionFile string // path to Telethon SQLite .session file (read-only)
	AppID       int    // Telegram API ID (api_id)
	AppHash     string // Telegram API Hash (api_hash)
	ChatID      string // "" or "me" for Saved Messages, or numeric peer/channel ID
	Proxy       string // optional socks5://host:port proxy URL
	Timeout     time.Duration
}

// MTProtoConfigFromEnv reads MTProto configuration from environment variables.
//
// Supported variables:
//   - TAAS_TG_SESSION (required)
//   - TAAS_TG_API_ID (fallback: TG_API_ID, TELEGRAM_API_ID)
//   - TAAS_TG_API_HASH (fallback: TG_API_HASH, TELEGRAM_API_HASH)
//   - TAAS_TG_CHAT_ID (optional, defaults to "me" / Saved Messages)
func MTProtoConfigFromEnv() (MTProtoConfig, error) {
	cfg := MTProtoConfig{
		SessionFile: strings.TrimSpace(os.Getenv("TAAS_TG_SESSION")),
		AppHash:     firstNonEmptyEnv("TAAS_TG_API_HASH", "TG_API_HASH", "TELEGRAM_API_HASH"),
		ChatID:      strings.TrimSpace(os.Getenv("TAAS_TG_CHAT_ID")),
		Proxy:       firstNonEmptyEnv("TAAS_TG_PROXY", "ALL_PROXY", "all_proxy", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"),
	}
	if cfg.ChatID == "" {
		cfg.ChatID = "me"
	}
	if rawID := firstNonEmptyEnv("TAAS_TG_API_ID", "TG_API_ID", "TELEGRAM_API_ID"); rawID != "" {
		id, err := strconv.Atoi(rawID)
		if err != nil || id <= 0 {
			return cfg, fmt.Errorf("invalid TAAS_TG_API_ID %q", rawID)
		}
		cfg.AppID = id
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Validate checks that required fields are present.
func (c MTProtoConfig) Validate() error {
	if strings.TrimSpace(c.SessionFile) == "" {
		return errors.New("mtproto: session file path is required (TAAS_TG_SESSION)")
	}
	if c.AppID <= 0 {
		return errors.New("mtproto: Telegram api_id is required (TAAS_TG_API_ID / TG_API_ID)")
	}
	if strings.TrimSpace(c.AppHash) == "" {
		return errors.New("mtproto: Telegram api_hash is required (TAAS_TG_API_HASH / TG_API_HASH)")
	}
	return nil
}

func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// MTProtoStorage stores chunks as documents in Telegram via MTProto using an
// existing Telethon user .session file. Unlike Bot API, it supports Saved
// Messages ("me") and files well above the 20 MB Bot API download limit.
type MTProtoStorage struct {
	cfg MTProtoConfig
}

var _ RemoteStorage = (*MTProtoStorage)(nil)

// NewMTProtoStorage validates cfg and verifies the session file can be parsed.
func NewMTProtoStorage(cfg MTProtoConfig) (*MTProtoStorage, error) {
	if cfg.ChatID == "" {
		cfg.ChatID = "me"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// Validate session file format eagerly without connecting.
	if _, err := LoadTelethonSession(cfg.SessionFile); err != nil {
		return nil, err
	}
	return &MTProtoStorage{cfg: cfg}, nil
}

// withClient connects using the read-only in-memory copy of the Telethon session.
func (s *MTProtoStorage) withClient(ctx context.Context, fn func(ctx context.Context, api *tg.Client) error) error {
	mem, err := loadSessionIntoMemory(ctx, s.cfg.SessionFile)
	if err != nil {
		return err
	}
	opts := telegram.Options{
		SessionStorage: mem,
	}
	if strings.TrimSpace(s.cfg.Proxy) != "" {
		dial, err := makeProxyDialer(s.cfg.Proxy)
		if err != nil {
			return err
		}
		opts.Resolver = dcs.Plain(dcs.PlainOptions{Dial: dial})
	}
	client := telegram.NewClient(s.cfg.AppID, s.cfg.AppHash, opts)
	return client.Run(ctx, func(ctx context.Context) error {
		status, err := client.Auth().Status(ctx)
		if err != nil {
			return fmt.Errorf("mtproto auth status: %w", err)
		}
		if !status.Authorized {
			return errors.New("mtproto: session is not authorized")
		}
		return fn(ctx, client.API())
	})
}

func makeProxyDialer(raw string) (dcs.DialFunc, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("mtproto proxy: %w", err)
	}
	if u.Scheme == "" {
		u, err = url.Parse("socks5://" + strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("mtproto proxy: %w", err)
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			pw, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: pw}
		}
		d, err := proxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 15 * time.Second})
		if err != nil {
			return nil, fmt.Errorf("mtproto socks5 proxy: %w", err)
		}
		if cd, ok := d.(proxy.ContextDialer); ok {
			return cd.DialContext, nil
		}
		return func(ctx context.Context, network, addr string) (net.Conn, error) {
			return d.Dial(network, addr)
		}, nil
	default:
		return nil, fmt.Errorf("mtproto proxy: unsupported scheme %q (use socks5://host:port)", u.Scheme)
	}
}

// Identity describes the authenticated Telegram account for a session.
type Identity struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
	Phone     string `json:"phone,omitempty"`
	IsBot     bool   `json:"isBot,omitempty"`
}

// WhoAmI verifies login using the configured Telethon session and returns account info.
func (s *MTProtoStorage) WhoAmI(ctx context.Context) (Identity, error) {
	var id Identity
	err := s.withClient(ctx, func(ctx context.Context, api *tg.Client) error {
		u, err := api.UsersGetFullUser(ctx, &tg.InputUserSelf{})
		if err != nil {
			return fmt.Errorf("mtproto get self: %w", err)
		}
		for _, raw := range u.Users {
			if user, ok := raw.(*tg.User); ok && user.Self {
				id = Identity{
					ID:        user.ID,
					Username:  user.Username,
					FirstName: user.FirstName,
					LastName:  user.LastName,
					Phone:     user.Phone,
					IsBot:     user.Bot,
				}
				return nil
			}
		}
		return errors.New("mtproto: self user not returned")
	})
	return id, err
}

func (s *MTProtoStorage) resolvePeer(ctx context.Context, api *tg.Client) (tg.InputPeerClass, *tg.InputChannel, error) {
	chat := strings.TrimSpace(s.cfg.ChatID)
	if chat == "" || strings.EqualFold(chat, "me") || strings.EqualFold(chat, "self") {
		return &tg.InputPeerSelf{}, nil, nil
	}
	targetID, err := strconv.ParseInt(chat, 10, 64)
	if err != nil {
		return nil, nil, fmt.Errorf("mtproto: unsupported chat_id %q (use \"me\" or numeric ID)", chat)
	}
	// Strip Telegram Bot API -100 prefix if present for channels/supergroups.
	var wantChannelID int64
	if strings.HasPrefix(chat, "-100") {
		wantChannelID, _ = strconv.ParseInt(strings.TrimPrefix(chat, "-100"), 10, 64)
	}

	// Fast path for basic groups (negative ID without -100 prefix):
	// MessagesGetChats finds them regardless of dialog pagination or folder.
	if targetID < 0 && !strings.HasPrefix(chat, "-100") {
		if res, err := api.MessagesGetChats(ctx, []int64{-targetID}); err == nil {
			var chats []tg.ChatClass
			switch r := res.(type) {
			case *tg.MessagesChats:
				chats = r.Chats
			case *tg.MessagesChatsSlice:
				chats = r.Chats
			}
			for _, c := range chats {
				if ch, ok := c.(*tg.Chat); ok && ch.ID == -targetID {
					return &tg.InputPeerChat{ChatID: ch.ID}, nil, nil
				}
			}
		}
	}

	// Search both active (0) and archived (1) dialog folders.
	for _, folderID := range []int{0, 1} {
		dialogs, err := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			FolderID:   folderID,
			OffsetPeer: &tg.InputPeerEmpty{},
			Limit:      100,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("mtproto get dialogs: %w", err)
		}
		var chats []tg.ChatClass
		var users []tg.UserClass
		switch d := dialogs.(type) {
		case *tg.MessagesDialogs:
			chats, users = d.Chats, d.Users
		case *tg.MessagesDialogsSlice:
			chats, users = d.Chats, d.Users
		}

		for _, c := range chats {
			switch ch := c.(type) {
			case *tg.Channel:
				if ch.ID == wantChannelID || ch.ID == targetID || -ch.ID == targetID {
					ic := &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
					return &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, ic, nil
				}
			case *tg.Chat:
				if ch.ID == targetID || -ch.ID == targetID {
					return &tg.InputPeerChat{ChatID: ch.ID}, nil, nil
				}
			}
		}
		for _, u := range users {
			if usr, ok := u.(*tg.User); ok && usr.ID == targetID {
				return &tg.InputPeerUser{UserID: usr.ID, AccessHash: usr.AccessHash}, nil, nil
			}
		}
	}
	return nil, nil, fmt.Errorf("mtproto: chat_id %q not found in dialogs", chat)
}

func encodeMTProtoRef(msgID int) string {
	return mtprotoRefPrefix + strconv.Itoa(msgID)
}

func decodeMTProtoRef(id string) (int, error) {
	if !strings.HasPrefix(id, mtprotoRefPrefix) {
		return 0, fmt.Errorf("invalid mtproto chunk ref %q", id)
	}
	raw := strings.TrimPrefix(id, mtprotoRefPrefix)
	mid, err := strconv.Atoi(raw)
	if err != nil || mid <= 0 {
		return 0, fmt.Errorf("invalid mtproto chunk ref %q", id)
	}
	return mid, nil
}

func randomInt64() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func extractMessageID(updates tg.UpdatesClass) (int, error) {
	switch u := updates.(type) {
	case *tg.UpdateShortSentMessage:
		return u.ID, nil
	case *tg.Updates:
		for _, upd := range u.Updates {
			switch m := upd.(type) {
			case *tg.UpdateMessageID:
				return m.ID, nil
			case *tg.UpdateNewMessage:
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID, nil
				}
			case *tg.UpdateNewChannelMessage:
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID, nil
				}
			}
		}
	case *tg.UpdatesCombined:
		for _, upd := range u.Updates {
			switch m := upd.(type) {
			case *tg.UpdateMessageID:
				return m.ID, nil
			case *tg.UpdateNewMessage:
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID, nil
				}
			case *tg.UpdateNewChannelMessage:
				if msg, ok := m.Message.(*tg.Message); ok {
					return msg.ID, nil
				}
			}
		}
	}
	return 0, errors.New("mtproto sendMedia: message id not found in updates")
}

// UploadChunk uploads chunkData as a document via MTProto.
func (s *MTProtoStorage) UploadChunk(ctx context.Context, chunkName string, chunkData io.Reader) (ChunkRef, error) {
	data, err := io.ReadAll(io.LimitReader(chunkData, MaxMTProtoChunkSize+1))
	if err != nil {
		return ChunkRef{}, err
	}
	if int64(len(data)) > MaxMTProtoChunkSize {
		return ChunkRef{}, fmt.Errorf("mtproto: chunk exceeds %d bytes", MaxMTProtoChunkSize)
	}
	sum := md5.Sum(data)
	hash := hex.EncodeToString(sum[:])

	var msgID int
	err = s.withClient(ctx, func(ctx context.Context, api *tg.Client) error {
		peer, _, err := s.resolvePeer(ctx, api)
		if err != nil {
			return err
		}
		fileName := chunkName + ".bin"
		inputFile, err := uploader.NewUploader(api).FromBytes(ctx, fileName, data)
		if err != nil {
			return fmt.Errorf("mtproto upload: %w", err)
		}
		updates, err := api.MessagesSendMedia(ctx, &tg.MessagesSendMediaRequest{
			Peer:     peer,
			Silent:   true,
			RandomID: randomInt64(),
			Media: &tg.InputMediaUploadedDocument{
				File:     inputFile,
				MimeType: "application/octet-stream",
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: fileName},
				},
			},
		})
		if err != nil {
			return fmt.Errorf("mtproto sendMedia: %w", err)
		}
		msgID, err = extractMessageID(updates)
		return err
	})
	if err != nil {
		return ChunkRef{}, err
	}
	return ChunkRef{
		ID:   encodeMTProtoRef(msgID),
		Size: int64(len(data)),
		Hash: hash,
	}, nil
}

// DownloadChunk fetches the message document identified by ref via MTProto.
func (s *MTProtoStorage) DownloadChunk(ctx context.Context, ref ChunkRef) (io.ReadCloser, error) {
	msgID, err := decodeMTProtoRef(ref.ID)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = s.withClient(ctx, func(ctx context.Context, api *tg.Client) error {
		_, ch, err := s.resolvePeer(ctx, api)
		if err != nil {
			return err
		}
		var res tg.MessagesMessagesClass
		ids := []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}}
		if ch != nil {
			res, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
				Channel: ch,
				ID:      ids,
			})
		} else {
			res, err = api.MessagesGetMessages(ctx, ids)
		}
		if err != nil {
			return fmt.Errorf("mtproto getMessages: %w", err)
		}
		var msgs []tg.MessageClass
		switch r := res.(type) {
		case *tg.MessagesMessages:
			msgs = r.Messages
		case *tg.MessagesMessagesSlice:
			msgs = r.Messages
		case *tg.MessagesChannelMessages:
			msgs = r.Messages
		}
		if len(msgs) == 0 {
			return fmt.Errorf("mtproto: message %d not found", msgID)
		}
		msg, ok := msgs[0].(*tg.Message)
		if !ok {
			return fmt.Errorf("mtproto: message %d is empty or deleted", msgID)
		}
		media, ok := msg.Media.(*tg.MessageMediaDocument)
		if !ok {
			return fmt.Errorf("mtproto: message %d has no document", msgID)
		}
		doc, ok := media.Document.(*tg.Document)
		if !ok {
			return fmt.Errorf("mtproto: message %d document is empty", msgID)
		}
		loc := doc.AsInputDocumentFileLocation("")
		if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &buf); err != nil {
			return fmt.Errorf("mtproto download: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(buf.Bytes())), nil
}

// DeleteChunk removes the message holding the chunk via MTProto.
func (s *MTProtoStorage) DeleteChunk(ctx context.Context, ref ChunkRef) error {
	msgID, err := decodeMTProtoRef(ref.ID)
	if err != nil {
		return err
	}
	return s.withClient(ctx, func(ctx context.Context, api *tg.Client) error {
		_, ch, err := s.resolvePeer(ctx, api)
		if err != nil {
			return err
		}
		if ch != nil {
			_, err = api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
				Channel: ch,
				ID:      []int{msgID},
			})
		} else {
			_, err = api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{
				Revoke: true,
				ID:     []int{msgID},
			})
		}
		if err != nil {
			return fmt.Errorf("mtproto deleteMessage: %w", err)
		}
		return nil
	})
}
