package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Henry-GongZY/TAAS/internal/fio"
	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"github.com/spf13/cobra"
)

var (
	indexPath string
	chunkSize int64
	debugFuse bool

	configPath  string
	encryptFlag bool
	keyFileFlag string

	// newStorage builds the remote backend; tests replace it with a mock.
	newStorage = func() (storage.RemoteStorage, error) {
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

// controller opens the backend and loads the persisted index.
func controller() (*fio.FileController, error) {
	cfg, err := loadConfigFile(configPath)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	inner, err := newStorage()
	if err != nil {
		return nil, err
	}
	// Always wrap: even with encryption off, previously encrypted chunks must
	// produce a clear "key required" error instead of garbage.
	st, err := storage.NewEncryptedStorage(inner, cs.Key, cs.Encrypt)
	if err != nil {
		return nil, err
	}
	c := fio.NewFileController(chunkSize, st)
	if err := c.LoadIndex(indexPath); err != nil {
		return nil, err
	}
	return c, nil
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
			c.SetIndexPath(indexPath) // persist every change made through the mount
			return fio.Mount(args[0], c, debugFuse)
		},
	}
	mountCmd.Flags().BoolVar(&debugFuse, "debug", false, "enable FUSE debug logging")

	RootCmd.AddCommand(putCmd, getCmd, lsCmd, rmCmd, mountCmd, keygenCmd)
}
