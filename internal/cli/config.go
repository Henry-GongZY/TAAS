package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
)

// Config is the optional on-disk configuration (~/.taas/config.json).
//
//	{ "encrypt": true, "key_file": "/home/me/.taas/key" }
//
// Precedence, lowest to highest: config file, environment, command-line flags.
type Config struct {
	// Encrypt enables client-side encryption of newly uploaded chunks.
	Encrypt bool `json:"encrypt"`
	// KeyFile is the path of the hex-encoded 32-byte key. When set, the key is
	// also used to read previously encrypted files even if Encrypt is false.
	KeyFile string `json:"key_file,omitempty"`
}

// Environment variables understood by the CLI.
const (
	envEncrypt = "TAAS_ENCRYPT"        // 1/true/0/false
	envKeyFile = "TAAS_KEY_FILE"       // path of the key file
	envKeyHex  = "TAAS_ENCRYPTION_KEY" // the key itself, 64 hex characters
)

func taasDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".taas"
	}
	return filepath.Join(home, ".taas")
}

func defaultConfigPath() string { return filepath.Join(taasDir(), "config.json") }
func defaultKeyPath() string    { return filepath.Join(taasDir(), "key") }

// loadConfigFile reads path; a missing file yields the zero Config.
func loadConfigFile(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // typos like "encrpyt" must not silently disable encryption
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("parse config %s: %w", path, err)
	}
	return c, nil
}

// overrides carries values set explicitly on the command line.
type overrides struct {
	encrypt *bool
	keyFile *string
}

// cryptoSettings is the resolved result.
type cryptoSettings struct {
	Key     []byte // nil when no key is available
	Encrypt bool
}

// resolveCrypto merges file, environment and flags and loads the key.
func resolveCrypto(cfg Config, getenv func(string) string, ov overrides) (cryptoSettings, error) {
	if v := getenv(envEncrypt); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return cryptoSettings{}, fmt.Errorf("%s: invalid boolean %q", envEncrypt, v)
		}
		cfg.Encrypt = b
	}
	if v := getenv(envKeyFile); v != "" {
		cfg.KeyFile = v
	}
	if ov.encrypt != nil {
		cfg.Encrypt = *ov.encrypt
	}
	if ov.keyFile != nil && *ov.keyFile != "" {
		cfg.KeyFile = *ov.keyFile
	}

	s := cryptoSettings{Encrypt: cfg.Encrypt}
	switch hexKey := getenv(envKeyHex); {
	case hexKey != "":
		k, err := storage.ParseKey(hexKey)
		if err != nil {
			return s, fmt.Errorf("%s: %w", envKeyHex, err)
		}
		s.Key = k
	case cfg.KeyFile != "":
		k, err := storage.LoadKeyFile(cfg.KeyFile)
		if err != nil {
			return s, fmt.Errorf("load key: %w", err)
		}
		s.Key = k
	case cfg.Encrypt:
		k, err := storage.LoadKeyFile(defaultKeyPath())
		if err != nil {
			return s, fmt.Errorf("encryption is enabled but no key is available (%v); create one with: taas keygen", err)
		}
		s.Key = k
	}
	return s, nil
}
