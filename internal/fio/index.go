package fio

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// indexFile is the on-disk format of the index.
type indexFile struct {
	Files map[string]*FileInfo `json:"files"`
	Dirs  []string             `json:"dirs,omitempty"`
}

// SaveIndex atomically writes the file index (name -> chunk map) to path.
// The file is created with mode 0600 because it describes private data.
func (c *FileController) SaveIndex(path string) error {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.saveIndexLocked(path)
}

func (c *FileController) saveIndexLocked(path string) error {
	idx := indexFile{Files: c.fileDB}
	for d := range c.dirs {
		idx.Dirs = append(idx.Dirs, d)
	}
	sort.Strings(idx.Dirs)
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".index-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// LoadIndex replaces the in-memory index with the one stored at path.
// A missing file is treated as an empty index.
func (c *FileController) LoadIndex(path string) error {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var idx indexFile
	if err := json.Unmarshal(data, &idx); err != nil {
		return fmt.Errorf("parse index %s: %w", path, err)
	}
	if idx.Files == nil {
		return fmt.Errorf("missing files map in index %s", path)
	}
	// Reject inconsistent metadata before replacing a working index. In
	// particular, a missing chunk would otherwise stall streaming readers.
	for name, fi := range idx.Files {
		if fi == nil || name == "" || name != cleanName(name) || fi.Name != name || fi.Size < 0 || fi.IsDir {
			return fmt.Errorf("invalid file entry %q", name)
		}
		for parent := parentOf(name); parent != ""; parent = parentOf(parent) {
			if idx.Files[parent] != nil {
				return fmt.Errorf("file ancestor of %q", name)
			}
		}
		remaining := fi.Size
		for _, ch := range fi.Chunks {
			if ch.Size <= 0 || ch.Size > remaining {
				return fmt.Errorf("invalid chunk size for %q", name)
			}
			remaining -= ch.Size
		}
		if remaining != 0 {
			return fmt.Errorf("incomplete chunks for %q", name)
		}
		fi.readers = new(sync.WaitGroup)
	}
	dirs := make(map[string]struct{}, len(idx.Dirs))
	for _, d := range idx.Dirs {
		if d == "" || d != cleanName(d) || idx.Files[d] != nil {
			return fmt.Errorf("invalid directory %q", d)
		}
		for parent := parentOf(d); parent != ""; parent = parentOf(parent) {
			if idx.Files[parent] != nil {
				return fmt.Errorf("file ancestor of %q", d)
			}
		}
		dirs[d] = struct{}{}
	}
	c.mu.Lock()
	c.fileDB, c.dirs = idx.Files, dirs
	c.mu.Unlock()
	return nil
}

// List returns the recorded files sorted by name.
func (c *FileController) List() []*FileInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*FileInfo, 0, len(c.fileDB))
	for _, fi := range c.fileDB {
		out = append(out, fi)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Tree builds a directory tree from the index; "/" in a remote name creates directories.
func (c *FileController) Tree() *DirTree {
	root := FileInfo{IsDir: true, ModTime: time.Now()}
	for _, fi := range c.List() {
		parts := strings.Split(strings.Trim(fi.Name, "/"), "/")
		cur := &root
		ok := true
		for _, dir := range parts[:len(parts)-1] {
			next := childByName(cur, dir)
			if next == nil {
				cur.Children = append(cur.Children, FileInfo{Name: dir, IsDir: true, ModTime: fi.ModTime})
				next = &cur.Children[len(cur.Children)-1]
			}
			if !next.IsDir { // a file already occupies this path component
				ok = false
				break
			}
			cur = next
		}
		last := parts[len(parts)-1]
		if !ok || last == "" || childByName(cur, last) != nil {
			continue
		}
		f := *fi
		f.Name = last
		cur.Children = append(cur.Children, f)
	}
	return &DirTree{Root: root}
}

func childByName(n *FileInfo, name string) *FileInfo {
	for i := range n.Children {
		if n.Children[i].Name == name {
			return &n.Children[i]
		}
	}
	return nil
}
