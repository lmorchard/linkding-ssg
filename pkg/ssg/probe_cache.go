package ssg

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// ProbeCache remembers which bookmarks have been asked for archived snapshots,
// so a build does not ask about the same tens of thousands of bookmarks again.
// Linkding has no bulk asset endpoint, so knowing that a bookmark has no
// snapshot costs one API request; without a cache every build pays that for the
// whole collection.
//
// A "no snapshot" answer is only trusted for a while: a snapshot is created by a
// background task after the bookmark exists, and creating one does not touch the
// bookmark's date_modified. The recheck window bounds how long a later archive
// can go unnoticed.
type ProbeCache struct {
	path    string
	entries map[int64]probeEntry
	dirty   bool
}

type probeEntry struct {
	// Modified is the bookmark's date_modified when the probe ran.
	Modified time.Time `json:"modified"`
	// ProbedAt is when the probe ran.
	ProbedAt time.Time `json:"probed_at"`
	// Has records that a completed snapshot existed. Its absence means the
	// answer was "no snapshot", which the recheck window expires.
	Has bool `json:"has,omitempty"`
}

// LoadProbeCache reads a probe cache. A missing or unreadable-as-JSON file
// starts an empty cache: the only cost is probing every bookmark once, so a
// damaged cache must never fail a build.
func LoadProbeCache(path string) (*ProbeCache, error) {
	c := &ProbeCache{path: path, entries: make(map[int64]probeEntry)}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, fmt.Errorf("reading probe cache %s: %w", path, err)
	}
	if len(data) == 0 {
		return c, nil
	}
	if err := json.Unmarshal(data, &c.entries); err != nil {
		log.Printf("Warning: ignoring unreadable probe cache %s: %v", path, err)
		c.entries = make(map[int64]probeEntry)
	}
	return c, nil
}

// Len reports how many bookmarks the cache knows about.
func (c *ProbeCache) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

// ShouldProbe reports whether bookmark still has to be asked for a snapshot.
// A bookmark is always asked when it is new to the cache, when it changed since
// the last probe, when the last answer was "there is a snapshot" but its file is
// gone (a download still has to happen), when it is newer than the recheck
// window (a fresh bookmark may be archived at any moment), or when its "no
// snapshot" answer is older than the recheck window.
func (c *ProbeCache) ShouldProbe(b linkding.Bookmark, now time.Time, recheck time.Duration) bool {
	reason, _ := c.Reason(b, now, recheck)
	return reason != ProbeSkip
}

// ProbeReason says why a bookmark is or is not asked for a snapshot.
type ProbeReason int

const (
	// ProbeSkip means the cached answer still stands.
	ProbeSkip ProbeReason = iota
	// ProbeNow means the answer cannot be trusted for this bookmark: it is new
	// to the cache, was edited, a snapshot was seen but its file is missing, or
	// it was saved too recently to assume it has no archive yet. These are never
	// deferred, so a new bookmark or a retry is never pushed back.
	ProbeNow
	// ProbeDue means a "no snapshot" answer aged out. Deferring these is safe,
	// which is what lets a build cap how many it takes on at once.
	ProbeDue
)

// Reason reports whether a bookmark has to be probed, and for a ProbeDue answer
// when its last answer was recorded, so the caller can take the oldest first.
func (c *ProbeCache) Reason(b linkding.Bookmark, now time.Time, recheck time.Duration) (ProbeReason, time.Time) {
	if c == nil {
		return ProbeNow, time.Time{}
	}
	entry, ok := c.entries[b.ID]
	if !ok {
		return ProbeNow, time.Time{}
	}
	if !entry.Modified.Equal(b.DateModified) {
		return ProbeNow, time.Time{}
	}
	if entry.Has {
		return ProbeNow, time.Time{}
	}
	if recheck <= 0 {
		return ProbeNow, time.Time{}
	}
	if newestDate(b).After(now.Add(-recheck)) {
		return ProbeNow, time.Time{}
	}
	if now.Sub(entry.ProbedAt) > recheck {
		return ProbeDue, entry.ProbedAt
	}
	return ProbeSkip, time.Time{}
}

// Record stores the outcome of one probe. has marks that a completed snapshot
// existed, whatever happened to its download: the next build tries again rather
// than forgetting it.
func (c *ProbeCache) Record(b linkding.Bookmark, has bool, now time.Time) {
	if c == nil {
		return
	}
	c.entries[b.ID] = probeEntry{Modified: b.DateModified, ProbedAt: now, Has: has}
	c.dirty = true
}

// Forget drops a bookmark's entry, so a failed probe is repeated next build
// instead of being cached as an answer.
func (c *ProbeCache) Forget(id int64) {
	if c == nil {
		return
	}
	if _, ok := c.entries[id]; ok {
		delete(c.entries, id)
		c.dirty = true
	}
}

// Prune drops entries for bookmarks that are no longer in the snapshot.
func (c *ProbeCache) Prune(bookmarks []linkding.Bookmark) {
	if c == nil {
		return
	}
	keep := make(map[int64]struct{}, len(bookmarks))
	for _, b := range bookmarks {
		keep[b.ID] = struct{}{}
	}
	for id := range c.entries {
		if _, ok := keep[id]; !ok {
			delete(c.entries, id)
			c.dirty = true
		}
	}
}

// newestDate is the most recent moment a bookmark was created or edited. A
// bookmark edited after its archive was made is re-probed, and one that is new
// may be archived minutes later.
func newestDate(b linkding.Bookmark) time.Time {
	newest := b.DateModified
	for _, t := range []time.Time{b.DateAdded, b.DateCreated} {
		if t.After(newest) {
			newest = t
		}
	}
	return newest
}

// Save writes the cache back when anything changed. The write is atomic: a
// build killed mid-write leaves the previous cache, not a truncated one.
func (c *ProbeCache) Save() error {
	if c == nil || !c.dirty {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0755); err != nil {
		return fmt.Errorf("creating probe cache directory: %w", err)
	}
	data, err := json.Marshal(c.entries)
	if err != nil {
		return fmt.Errorf("encoding probe cache: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(c.path), ".probe-cache-*.tmp")
	if err != nil {
		return fmt.Errorf("writing probe cache: %w", err)
	}
	tempPath := temp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("writing probe cache: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("writing probe cache: %w", err)
	}
	if err := os.Rename(tempPath, c.path); err != nil {
		return fmt.Errorf("replacing probe cache: %w", err)
	}
	c.dirty = false
	return nil
}
