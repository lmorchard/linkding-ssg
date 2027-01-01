package ssg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// dimEntry remembers one image's decoded header size, tied to the file's size
// and modification time so a replaced asset is measured again.
type dimEntry struct {
	Width  int   `json:"w"`
	Height int   `json:"h"`
	Size   int64 `json:"size"`
	Mtime  int64 `json:"mtime"`
}

// DimCache remembers preview and thumbnail sizes between builds.
//
// Reading an image header is cheap per file but not free: a full build touches
// tens of thousands of previews, and the two minutes spent decoding them dwarf
// a stat each. Assets are content-addressed copies that rarely change, so a
// size+mtime match is enough to trust a remembered answer.
type DimCache struct {
	path    string
	mu      sync.Mutex
	entries map[string]dimEntry
	dirty   bool
}

type dimCacheFile struct {
	Version int                 `json:"version"`
	Entries map[string]dimEntry `json:"entries"`
}

const dimCacheVersion = 1

// LoadDimCache reads the cache at path. A missing, unreadable or stale-format
// file yields an empty cache: the cost of losing it is one build that decodes
// headers again, never a wrong answer.
func LoadDimCache(path string) *DimCache {
	c := &DimCache{path: path, entries: make(map[string]dimEntry)}
	if path == "" {
		return c
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var f dimCacheFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != dimCacheVersion {
		return c
	}
	for rel, e := range f.Entries {
		if e.Width > 0 && e.Height > 0 && e.Size > 0 {
			c.entries[rel] = e
		}
	}
	return c
}

// lookup reports a remembered size, provided the file still has the same size
// and modification time it had when the size was decoded.
func (c *DimCache) lookup(rel string, size, mtime int64) (int, int, bool) {
	if c == nil {
		return 0, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[rel]
	if !ok || e.Size != size || e.Mtime != mtime {
		return 0, 0, false
	}
	return e.Width, e.Height, true
}

// store records a decoded size for the file's current size and mtime.
func (c *DimCache) store(rel string, size, mtime int64, w, h int) {
	if c == nil || w <= 0 || h <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[rel]; ok && e.Width == w && e.Height == h && e.Size == size && e.Mtime == mtime {
		return
	}
	c.entries[rel] = dimEntry{Width: w, Height: h, Size: size, Mtime: mtime}
	c.dirty = true
}

// Save writes the cache when something changed. Writes land atomically so a
// crash mid-write cannot leave a half-file that the next build must discard.
func (c *DimCache) Save() error {
	if c == nil || c.path == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return nil
	}
	data, err := json.Marshal(dimCacheFile{Version: dimCacheVersion, Entries: c.entries})
	if err != nil {
		return fmt.Errorf("encoding dim cache: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return fmt.Errorf("creating dim cache dir: %w", err)
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("writing dim cache: %w", err)
	}
	if err := os.Rename(tmp, c.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replacing dim cache: %w", err)
	}
	c.dirty = false
	return nil
}

// SaveDimCache persists the image sizes this build decoded. It writes nothing
// when no size changed, and does nothing when the cache is disabled.
func (g *Generator) SaveDimCache() error {
	return g.opts.DimCache.Save()
}

// Len reports how many sizes the cache holds, for logging and tests.
func (c *DimCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// imageDims returns the intrinsic size of a file under OutputDir, consulting
// the dim cache before decoding. It reports ok=false for files it cannot read
// or whose format has no registered decoder (webp), which callers treat as
// "no dimensions known" rather than an error.
func (g *Generator) imageDims(rel string) (int, int, bool) {
	full := filepath.Join(g.opts.OutputDir, rel)
	fi, err := os.Stat(full)
	if err != nil {
		return 0, 0, false
	}
	size, mtime := fi.Size(), fi.ModTime().UnixNano()
	if w, h, ok := g.opts.DimCache.lookup(rel, size, mtime); ok {
		return w, h, true
	}
	cfg, _, err := decodeConfigFile(full)
	if err != nil {
		return 0, 0, false
	}
	g.opts.DimCache.store(rel, size, mtime, cfg.Width, cfg.Height)
	return cfg.Width, cfg.Height, true
}
