package store

// Versioned migration support (Tech_Design §3): schema versions are
// forward-only. An older file is backed up to <name>.v<old>.bak before
// the first rewrite; a newer file is refused rather than overwritten.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNewerVersion is returned when a file was written by a newer build.
var ErrNewerVersion = errors.New("store: file version is newer than this build")

// backupFile copies path to <path>.v<oldVersion>.bak at 0600 and returns
// the backup path. An existing backup is kept: it is the original file
// from before the first migration.
func backupFile(path string, oldVersion int) (string, error) {
	bak := fmt.Sprintf("%s.v%d.bak", path, oldVersion)
	if _, err := os.Stat(bak); err == nil {
		return bak, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(bak, data, 0o600); err != nil {
		return "", err
	}
	return bak, nil
}

// writeFileAtomic creates the parent directory and replaces path with
// data via a temp file in the same directory.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
