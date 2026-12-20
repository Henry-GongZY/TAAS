package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gotd/td/crypto"
	"github.com/gotd/td/session"
	_ "modernc.org/sqlite"
)

// LoadTelethonSession reads a Telethon SQLite .session file in read-only mode
// and converts its primary session row into a gotd session.Data struct.
// The original .session file is never modified.
func LoadTelethonSession(path string) (*session.Data, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("telethon session: path is required")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("telethon session: resolve path: %w", err)
	}
	if _, err := os.Stat(absPath); err != nil {
		return nil, fmt.Errorf("telethon session: %w", err)
	}

	dsn := sqliteReadOnlyDSN(absPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("telethon session: open sqlite: %w", err)
	}
	defer db.Close()

	var (
		dcID       int
		serverAddr string
		port       int
		authKey    []byte
	)
	err = db.QueryRow(
		"SELECT dc_id, server_address, port, auth_key FROM sessions LIMIT 1",
	).Scan(&dcID, &serverAddr, &port, &authKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("telethon session: sessions table is empty")
		}
		return nil, fmt.Errorf("telethon session: read sessions row: %w", err)
	}

	if dcID <= 0 {
		return nil, fmt.Errorf("telethon session: invalid dc_id %d", dcID)
	}
	if strings.TrimSpace(serverAddr) == "" {
		return nil, errors.New("telethon session: empty server_address")
	}
	if port <= 0 || port > 65535 {
		return nil, fmt.Errorf("telethon session: invalid port %d", port)
	}
	if len(authKey) != len(crypto.Key{}) {
		return nil, fmt.Errorf("telethon session: invalid auth_key length %d (want %d)", len(authKey), len(crypto.Key{}))
	}

	var key crypto.Key
	copy(key[:], authKey)
	id := key.WithID().ID

	return &session.Data{
		DC:        dcID,
		Addr:      net.JoinHostPort(serverAddr, strconv.Itoa(port)),
		AuthKey:   key[:],
		AuthKeyID: id[:],
	}, nil
}

// sqliteReadOnlyDSN builds a cross-platform file: URI that opens SQLite read-only.
func sqliteReadOnlyDSN(absPath string) string {
	slashPath := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slashPath,
		RawQuery: "mode=ro&_pragma=busy_timeout(5000)",
	}
	return u.String()
}

// loadSessionIntoMemory converts a Telethon SQLite session file into a gotd
// in-memory session storage so the source .session file is never mutated.
func loadSessionIntoMemory(ctx context.Context, path string) (*session.StorageMemory, error) {
	data, err := LoadTelethonSession(path)
	if err != nil {
		return nil, err
	}
	mem := &session.StorageMemory{}
	loader := session.Loader{Storage: mem}
	if err := loader.Save(ctx, data); err != nil {
		return nil, fmt.Errorf("telethon session: encode into memory: %w", err)
	}
	return mem, nil
}
