package cli

import (
	"fmt"
	"github.com/Henry-GongZY/TAAS/internal/fio/storage"
	"os"
	"path/filepath"
)

// Lock a stable sibling: saving the index replaces its inode. Never unlink
// the lock file, as a competing process may already have opened it.
func lockIndex(path string) (*os.File, error) {
	if path == "" {
		return nil, fmt.Errorf("empty index path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock index %q (another TAAS process may be using it): %w", path, err)
	}
	return f, nil
}

type lockedStorage struct {
	storage.RemoteStorage
	lock *os.File
}

func (s *lockedStorage) Close() error {
	defer s.lock.Close()
	if closer, ok := s.RemoteStorage.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}
