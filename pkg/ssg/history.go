package ssg

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// HistoryFile records the last full build. Like FingerprintFile it lives in
// the output directory, so deleting the output forces a full build.
const HistoryFile = ".linkding-ssg-history"

// History is what the last full build recorded: where it divided recent
// bookmarks from history, the highest bookmark ID it saw, how many pages went
// into the history search index, and a fingerprint of everything except the
// bookmarks, so that any change that alters old pages forces another full
// build.
type History struct {
	Boundary     time.Time `json:"boundary"`
	MaxID        int64     `json:"max_id"`
	Days         int       `json:"history_days"`
	Site         string    `json:"site"`
	HistoryPages int       `json:"history_pages"`
}

// Scope is the division the full build recorded.
func (h History) Scope() Scope { return Scope{Boundary: h.Boundary} }

// ReadHistory returns the last full build's record, and false when there is
// none or it cannot be read.
func ReadHistory(outputDir string) (History, bool) {
	data, err := os.ReadFile(filepath.Join(outputDir, HistoryFile))
	if err != nil {
		return History{}, false
	}
	var h History
	if err := json.Unmarshal(data, &h); err != nil || h.Boundary.IsZero() {
		return History{}, false
	}
	return h, true
}

// WriteHistory records a complete full build into outputDir.
func WriteHistory(outputDir string, h History) error {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outputDir, HistoryFile), append(data, '\n'), 0o644)
}

// ClearHistory forgets the boundary, so an interrupted full build is followed
// by another full build.
func ClearHistory(outputDir string) error {
	err := os.Remove(filepath.Join(outputDir, HistoryFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
