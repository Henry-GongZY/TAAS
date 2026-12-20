//go:build windows

package fio

import "errors"

// Mount is not supported on Windows because go-fuse requires POSIX FUSE.
func Mount(mountPoint string, ctrl *FileController, debug bool) error {
	return errors.New("FUSE mount is not supported on Windows")
}
