package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Henry-GongZY/TAAS/internal/fio"
	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"github.com/Henry-GongZY/TAAS/internal/server"
	"github.com/spf13/cobra"
)

var (
	indexPath string
	chunkSize int64
	debugFuse bool

	configPath  string
	encryptFlag bool
	keyFileFlag string

	serveAddr   string
	serveWebDir string
	serveDemo   bool

	// newStorage builds the remote backend; tests replace it with a mock.
	// When TAAS_TG_SESSION is set (or TAAS_TG_BACKEND=mtproto), it uses the
	// MTProto backend with a Telethon .session file; otherwise Bot API is used.
	newStorage = func() (storage.RemoteStorage, error) {
		if strings.TrimSpace(getenv("TAAS_TG_SESSION")) != "" || strings.EqualFold(strings.TrimSpace(getenv("TAAS_TG_BACKEND")), "mtproto") {
			cfg, err := storage.MTProtoConfigFromEnv()
			if err != nil {
				return nil, err
			}
			return storage.NewMTProtoStorage(cfg)
		}
		cfg, err := storage.TelegramConfigFromEnv()
		if err != nil {
			return nil, err
		}
		return storage.NewTelegramStorage(cfg)
	}

	// getenv is replaceable in tests.
	getenv = os.Getenv
)

func defaultIndexPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".taas-index.json"
	}
	return filepath.Join(home, ".taas", "index.json")
}

func controllerWithMeta() (*fio.FileController, cryptoSettings, error) {
	cfg, err := loadConfigFile(configPath)
	if err != nil {
		return nil, cryptoSettings{}, err
	}
	var ov overrides
	if f := RootCmd.PersistentFlags(); f.Changed("encrypt") {
		ov.encrypt = &encryptFlag
	}
	if f := RootCmd.PersistentFlags(); f.Changed("key-file") {
		ov.keyFile = &keyFileFlag
	}
	cs, err := resolveCrypto(cfg, getenv, ov)
	if err != nil {
		return nil, cryptoSettings{}, err
	}
	inner, err := newStorage()
	if err != nil {
		return nil, cryptoSettings{}, err
	}
	// Always wrap: even with encryption off, previously encrypted chunks must
	// produce a clear "key required" error instead of garbage.
	st, err := storage.NewEncryptedStorage(inner, cs.Key, cs.Encrypt)
	if err != nil {
		return nil, cryptoSettings{}, err
	}
	c := fio.NewFileController(chunkSize, st)
	if err := c.LoadIndex(indexPath); err != nil {
		return nil, cryptoSettings{}, err
	}
	return c, cs, nil
}

// controller opens the backend and loads the persisted index.
func controller() (*fio.FileController, error) {
	c, _, err := controllerWithMeta()
	return c, err
}

func init() {
	RootCmd.PersistentFlags().StringVar(&indexPath, "index", defaultIndexPath(), "path of the local file index")
	RootCmd.PersistentFlags().Int64Var(&chunkSize, "chunk-size", fio.DefaultChunkSize, "chunk size in bytes (must stay below Telegram's 20MB limit)")

	RootCmd.PersistentFlags().StringVar(&configPath, "config", defaultConfigPath(), "path of the optional JSON config file")
	RootCmd.PersistentFlags().BoolVar(&encryptFlag, "encrypt", false, "encrypt new chunks client-side with AES-256-GCM (overrides config and "+envEncrypt+")")
	RootCmd.PersistentFlags().StringVar(&keyFileFlag, "key-file", "", "path of the encryption key file (default ~/.taas/key when encryption is enabled)")

	keygenCmd := &cobra.Command{
		Use:   "keygen [path]",
		Short: "Generate an encryption key file (default ~/.taas/key)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := defaultKeyPath()
			if len(args) == 1 {
				p = args[0]
			}
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				return err
			}
			k, err := storage.GenerateKey()
			if err != nil {
				return err
			}
			if err := storage.WriteKeyFile(p, k); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "key written to %s\nBACK IT UP: files encrypted with it cannot be recovered without it.\n", p)
			return nil
		},
	}

	putCmd := &cobra.Command{
		Use:   "put <local-file> [remote-name]",
		Short: "Upload a file",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			remote := filepath.Base(args[0])
			if len(args) == 2 {
				remote = args[1]
			}
			c, err := controller()
			if err != nil {
				return err
			}
			defer c.Close()
			fi, err := c.UploadFile(cmd.Context(), args[0], remote)
			if err != nil {
				return err
			}
			if err := c.SaveIndex(indexPath); err != nil {
				return err
			}
			note := ""
			if len(fi.Chunks) > 0 && fi.Chunks[0].Ref.Enc != "" {
				note = ", encrypted"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "uploaded %s (%d bytes, %d chunks%s)\n", remote, fi.Size, len(fi.Chunks), note)
			return nil
		},
	}

	getCmd := &cobra.Command{
		Use:   "get <remote-name> <local-file>",
		Short: "Download a file",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := controller()
			if err != nil {
				return err
			}
			defer c.Close()
			return c.DownloadFile(cmd.Context(), args[0], args[1])
		},
	}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List stored files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := controller()
			if err != nil {
				return err
			}
			defer c.Close()
			for _, fi := range c.List() {
				fmt.Fprintf(cmd.OutOrStdout(), "%10d  %s\n", fi.Size, fi.Name)
			}
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <remote-name>",
		Short: "Delete a stored file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := controller()
			if err != nil {
				return err
			}
			defer c.Close()
			delErr := c.DeleteFile(cmd.Context(), args[0])
			// persist even on partial failure: the entry is already gone from the index
			if err := c.SaveIndex(indexPath); err != nil {
				return err
			}
			return delErr
		},
	}

	mountCmd := &cobra.Command{
		Use:   "mount <mountpoint>",
		Short: "Mount the stored files as a filesystem (needs FUSE)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := controller()
			if err != nil {
				return err
			}
			defer c.Close()
			c.SetIndexPath(indexPath) // persist every change made through the mount
			return fio.Mount(args[0], c, debugFuse)
		},
	}
	mountCmd.Flags().BoolVar(&debugFuse, "debug", false, "enable FUSE debug logging")

	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the local HTTP API and web UI server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				c    *fio.FileController
				opts server.Options
			)
			if serveDemo {
				c, opts = newDemoController()
			} else {
				var cs cryptoSettings
				var err error
				c, cs, err = controllerWithMeta()
				if err != nil {
					return err
				}
				c.SetIndexPath(indexPath)
				backend := "bot-api"
				chatID := strings.TrimSpace(getenv("TAAS_TG_CHAT_ID"))
				if strings.TrimSpace(getenv("TAAS_TG_SESSION")) != "" || strings.EqualFold(strings.TrimSpace(getenv("TAAS_TG_BACKEND")), "mtproto") {
					backend = "mtproto"
					if chatID == "" {
						chatID = "me"
					}
				}
				opts = server.Options{
					ChunkSize: chunkSize,
					Encrypt:   cs.Encrypt,
					HasKey:    len(cs.Key) > 0,
					Backend:   backend,
					ChatID:    chatID,
				}
			}
			defer c.Close()
			opts.WebDir = serveWebDir
			srv := server.New(c, opts)
			fmt.Fprintf(cmd.OutOrStdout(), "TAAS web server listening on http://%s (demo=%v)\n", serveAddr, serveDemo)
			return http.ListenAndServe(serveAddr, srv)
		},
	}
	serveCmd.Flags().StringVar(&serveAddr, "addr", "127.0.0.1:8080", "address to listen on")
	serveCmd.Flags().StringVar(&serveWebDir, "web-dir", "web/dist", "directory containing built frontend assets")
	serveCmd.Flags().BoolVar(&serveDemo, "demo", false, "run with in-memory mock storage and sample files")

	whoamiCmd := &cobra.Command{
		Use:   "whoami",
		Short: "Verify MTProto login using a Telethon .session file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := storage.MTProtoConfigFromEnv()
			if err != nil {
				return err
			}
			st, err := storage.NewMTProtoStorage(cfg)
			if err != nil {
				return err
			}
			defer st.Close()
			id, err := st.WhoAmI(cmd.Context())
			if err != nil {
				return err
			}
			name := strings.TrimSpace(id.FirstName + " " + id.LastName)
			if id.Username != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "logged in as %s (@%s, id=%d)\n", name, id.Username, id.ID)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "logged in as %s (id=%d)\n", name, id.ID)
			}
			return nil
		},
	}

	chatsCmd := &cobra.Command{
		Use:   "chats",
		Short: "List Telegram chats/channels accessible via MTProto session",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := storage.MTProtoConfigFromEnv()
			if err != nil {
				return err
			}
			st, err := storage.NewMTProtoStorage(cfg)
			if err != nil {
				return err
			}
			defer st.Close()
			chats, err := st.ListChats(cmd.Context())
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "CHAT_ID\tTYPE\tFOLDER\tTITLE")
			for _, ch := range chats {
				folder := "active"
				if ch.Archived {
					folder = "archived"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ch.ID, ch.Type, folder, ch.Title)
			}
			return tw.Flush()
		},
	}

	RootCmd.AddCommand(putCmd, getCmd, lsCmd, rmCmd, mountCmd, keygenCmd, serveCmd, whoamiCmd, chatsCmd)
}

func newDemoController() (*fio.FileController, server.Options) {
	mock := storage.NewMockRemoteStorage()
	key, _ := storage.GenerateKey()
	enc, _ := storage.NewEncryptedStorage(mock, key, true)
	c := fio.NewFileController(64*1024, enc)
	ctx := context.Background()
	now := time.Now()
	_ = c.Mkdir("文档")
	_ = c.Mkdir("备份")
	_ = c.Mkdir("媒体")
	_, _ = c.UploadReader(ctx, "README.md", strings.NewReader("# TAAS\n\nTelegram as a storage demo workspace.\n"), now.Add(-2*time.Hour))
	_, _ = c.UploadReader(ctx, "文档/架构设计.md", strings.NewReader("# 架构设计\n\nCLI / FUSE / Web UI -> FileController -> EncryptedStorage -> TelegramStorage\n"), now.Add(-40*time.Minute))
	_, _ = c.UploadReader(ctx, "文档/使用规范.txt", strings.NewReader("1. 使用私有群组或频道存放分片\n2. 遵守 Bot API 限流与 retry_after\n3. 妥善备份 index.json 与密钥\n"), now.Add(-3*time.Hour))
	_, _ = c.UploadReader(ctx, "备份/index-snapshot.json", strings.NewReader(`{"files":{},"dirs":["文档","备份","媒体"]}`), now.Add(-24*time.Hour))
	_, _ = c.UploadReader(ctx, "媒体/sample-video.mp4", strings.NewReader(strings.Repeat("0123456789abcdef", 9500)), now.Add(-6*time.Hour))

	return c, server.Options{
		ChunkSize: 64 * 1024,
		Encrypt:   true,
		HasKey:    true,
		Demo:      true,
		Backend:   "demo",
		ChatID:    "in-memory",
	}
}
