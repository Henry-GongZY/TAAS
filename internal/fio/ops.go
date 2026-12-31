package fio

import (
	"sort"
	"strings"
)

// DirEntry is one child returned by ListDir.
type DirEntry struct {
	Name  string
	IsDir bool
	Info  *FileInfo // nil for directories
}

// isDirLocked reports whether name is a directory: the root, an explicit
// directory, or the implicit parent of any file/directory. Caller holds c.mu.
func (c *FileController) isDirLocked(name string) bool {
	if name == "" {
		return true
	}
	if _, ok := c.dirs[name]; ok {
		return true
	}
	prefix := name + "/"
	for n := range c.fileDB {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}
	for d := range c.dirs {
		if strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return false
}

// hasChildrenLocked reports whether anything lives below directory name.
func (c *FileController) hasChildrenLocked(name string) bool {
	prefix := name + "/"
	for n := range c.fileDB {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}
	for d := range c.dirs {
		if strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return false
}

// keepParentLocked makes the parent of a removed/moved entry explicit so the
// directory does not silently vanish when its last file leaves (POSIX semantics).
func (c *FileController) keepParentLocked(name string) {
	if p := parentOf(name); p != "" && !c.isDirLocked(p) {
		c.dirs[p] = struct{}{}
	}
}

// Kind classifies name. For files it also returns the metadata.
func (c *FileController) Kind(name string) (isDir bool, fi *FileInfo, err error) {
	name = cleanName(name)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if f, ok := c.fileDB[name]; ok {
		return false, f, nil
	}
	if c.isDirLocked(name) {
		return true, nil, nil
	}
	return false, nil, ErrNotFound
}

// ListDir returns the direct children of directory dir, sorted by name.
func (c *FileController) ListDir(dir string) ([]DirEntry, error) {
	dir = cleanName(dir)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.fileDB[dir]; ok {
		return nil, ErrNotDir
	}
	if !c.isDirLocked(dir) {
		return nil, ErrNotFound
	}
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	seen := map[string]*DirEntry{}
	add := func(full string, info *FileInfo) {
		if !strings.HasPrefix(full, prefix) || full == dir {
			return
		}
		rest := full[len(prefix):]
		if rest == "" {
			return
		}
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			seen[rest[:i]] = &DirEntry{Name: rest[:i], IsDir: true}
			return
		}
		if info != nil {
			seen[rest] = &DirEntry{Name: rest, Info: info}
		} else if _, exists := seen[rest]; !exists {
			seen[rest] = &DirEntry{Name: rest, IsDir: true}
		}
	}
	for n, fi := range c.fileDB {
		add(n, fi)
	}
	for d := range c.dirs {
		add(d, nil)
	}
	out := make([]DirEntry, 0, len(seen))
	for _, e := range seen {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Mkdir creates an (initially empty) directory.
func (c *FileController) Mkdir(name string) error {
	name = cleanName(name)
	if name == "" {
		return ErrExists
	}
	return c.updateIndex(func() error {
		for p := parentOf(name); p != ""; p = parentOf(p) {
			if _, ok := c.fileDB[p]; ok {
				return ErrNotDir
			}
		}
		if _, ok := c.fileDB[name]; ok || c.isDirLocked(name) {
			return ErrExists
		}
		c.dirs[name] = struct{}{}
		return nil
	})
}

// Rmdir removes an empty directory.
func (c *FileController) Rmdir(name string) error {
	name = cleanName(name)
	if name == "" {
		return ErrInvalidName
	}
	return c.updateIndex(func() error {
		if _, ok := c.fileDB[name]; ok {
			return ErrNotDir
		}
		if !c.isDirLocked(name) {
			return ErrNotFound
		}
		if c.hasChildrenLocked(name) {
			return ErrNotEmpty
		}
		delete(c.dirs, name)
		c.keepParentLocked(name)
		return nil
	})
}

// Rename moves a file or a whole directory. Only the index changes: chunks
// stay where they are, so renaming is instant and costs no Telegram calls.
// An existing file at the destination is replaced.
func (c *FileController) Rename(oldName, newName string) error {
	return c.rename(oldName, newName, false)
}

func (c *FileController) rename(oldName, newName string, noReplace bool) error {
	from, to := cleanName(oldName), cleanName(newName)
	if from == "" || to == "" {
		return ErrInvalidName
	}
	if from == to {
		_, _, err := c.Kind(from)
		if err == nil && noReplace {
			return ErrExists
		}
		return err
	}
	var replaced *FileInfo
	if err := c.updateIndex(func() error {
		if noReplace && (c.fileDB[to] != nil || c.isDirLocked(to)) {
			return ErrExists
		}
		for p := parentOf(to); p != ""; p = parentOf(p) {
			if _, ok := c.fileDB[p]; ok {
				return ErrNotDir
			}
		}
		if fi, ok := c.fileDB[from]; ok {
			if c.isDirLocked(to) {
				return ErrIsDir
			}
			replaced = c.fileDB[to]
			nf := *fi // entries are immutable once published
			nf.Name, nf.Path = to, to
			delete(c.fileDB, from)
			c.fileDB[to] = &nf
			c.keepParentLocked(from)
		} else if c.isDirLocked(from) {
			if strings.HasPrefix(to, from+"/") {
				return ErrInvalidName // cannot move a directory into itself
			}
			if _, ok := c.fileDB[to]; ok {
				return ErrNotDir
			}
			if c.hasChildrenLocked(to) {
				return ErrNotEmpty
			}
			prefix := from + "/"
			for n, fi := range c.fileDB {
				if strings.HasPrefix(n, prefix) {
					nn := to + "/" + n[len(prefix):]
					nf := *fi
					nf.Name, nf.Path = nn, nn
					delete(c.fileDB, n)
					c.fileDB[nn] = &nf
				}
			}
			for d := range c.dirs {
				if strings.HasPrefix(d, prefix) {
					delete(c.dirs, d)
					c.dirs[to+"/"+d[len(prefix):]] = struct{}{}
				}
			}
			delete(c.dirs, from)
			c.dirs[to] = struct{}{} // keep the (possibly empty) directory itself
			c.keepParentLocked(from)
		} else {
			return ErrNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	if replaced != nil {
		replaced.readers.Wait()
		c.rollback(replaced.Chunks)
	}
	return nil
}
