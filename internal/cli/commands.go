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

	// newStorage builds the remote backend; tests replace it with a mock.
	newStorage = func() (storage.RemoteStorage, error) {
		cfg, err := storage.TelegramConfigFromEnv()
		if err != nil {
			return nil, err
		}
		return storage.NewTelegramStorage(cfg)
	}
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
	st, err := newStorage()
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
			fmt.Fprintf(cmd.OutOrStdout(), "uploaded %s (%d bytes, %d chunks)\n", remote, fi.Size, len(fi.Chunks))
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

	RootCmd.AddCommand(putCmd, getCmd, lsCmd, rmCmd, mountCmd)
}
