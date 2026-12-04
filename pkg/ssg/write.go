package ssg

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

// writeIfChanged writes content to path unless the file already holds exactly
// those bytes, and reports whether it wrote. A file left alone keeps its
// modification time, so rsync skips it and the disk takes no write for it.
func writeIfChanged(path string, content []byte) (bool, error) {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(content)) {
		existing, err := os.ReadFile(path)
		if err == nil && bytes.Equal(existing, content) {
			return false, nil
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("creating directory %s: %w", dir, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", path, err)
	}
	return true, nil
}
