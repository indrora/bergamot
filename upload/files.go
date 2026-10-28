package upload

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StoredFile is one file in the uploads directory.
type StoredFile struct {
	Name    string // base name, <uuid><ext>
	UUID    string // name up to the first dot
	Size    int64
	ModTime time.Time
}

// ListFiles enumerates the uploads directory. Temp files from uploads in
// flight (".incoming-*") and subdirectories are skipped.
func (p *Pipeline) ListFiles() ([]StoredFile, error) {
	if p == nil || p.Dir == "" {
		return nil, errors.New("upload: no directory")
	}
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return nil, err
	}
	out := make([]StoredFile, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // vanished between readdir and stat
		}
		uuid, _, _ := strings.Cut(name, ".")
		out = append(out, StoredFile{Name: name, UUID: uuid, Size: info.Size(), ModTime: info.ModTime()})
	}
	return out, nil
}

// RemoveFile deletes one file from the uploads directory by base name.
// Anything that is not a plain base name is refused so a bad record can
// never reach outside the directory.
func (p *Pipeline) RemoveFile(name string) error {
	if p == nil || p.Dir == "" {
		return errors.New("upload: no directory")
	}
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return errors.New("upload: refusing to remove " + name)
	}
	err := os.Remove(filepath.Join(p.Dir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
