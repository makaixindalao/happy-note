package store

import (
	"os"
	"sync"
	"time"
)

// files lets reads run together but never while a file is being replaced:
// Windows cannot rename over a file that anyone has open.
var files sync.RWMutex

// ReadFile reads a document; use it instead of os.ReadFile for anything that
// WriteFile may replace.
func ReadFile(file string) ([]byte, error) {
	files.RLock()
	defer files.RUnlock()
	return os.ReadFile(file)
}

// replace renames tmp over file. Other programs (virus scanners, backup tools)
// may hold the file for a moment, so a refusal is retried for about a second.
func replace(tmp, file string) (err error) {
	files.Lock()
	defer files.Unlock()
	for wait := time.Millisecond; wait < time.Second; wait *= 2 {
		if err = os.Rename(tmp, file); err == nil || !os.IsPermission(err) {
			return err
		}
		time.Sleep(wait)
	}
	return err
}

// Refresh rereads one document's file details after it was written directly.
func (s *Store) Refresh(id string) error {
	d, ok := s.Doc(id)
	if !ok {
		return ErrNotFound
	}
	file, err := s.File(d.Box, d.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	props, err := readHeader(file)
	if err != nil {
		return err
	}
	d.Title, d.Icon, d.Mtime, d.Size = props["title"], props["icon"], info.ModTime().UnixMilli(), info.Size()
	s.mu.Lock()
	s.docs[id] = &d
	s.mu.Unlock()
	return nil
}
