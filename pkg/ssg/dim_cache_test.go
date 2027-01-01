package ssg

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writePNG writes an image of the given size to rel under dir.
func writePNG(t *testing.T, dir, rel string, w, h int) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{10, 20, 30, 255})
	f, err := os.Create(full)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatalf("encode: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return full
}

// newDimGenerator builds a generator whose output dir is dir and whose dim
// cache sits at cachePath.
func newDimGenerator(t *testing.T, dir, cachePath string) *Generator {
	t.Helper()
	g, err := NewGenerator(GeneratorOptions{OutputDir: dir, DimCache: LoadDimCache(cachePath)})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	return g
}

// A remembered size must be used as-is: if the cache is consulted, a deliberately
// wrong entry for a file whose size and mtime still match wins over decoding.
func TestDimCacheUsesRememberedSizeWithoutDecoding(t *testing.T) {
	dir := t.TempDir()
	full := writePNG(t, dir, "static/assets/aa/shot.png", 400, 300)
	fi, err := os.Stat(full)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	cache := LoadDimCache(filepath.Join(dir, "dims.json"))
	cache.store("static/assets/aa/shot.png", fi.Size(), fi.ModTime().UnixNano(), 111, 222)

	g := newDimGenerator(t, dir, filepath.Join(dir, "dims.json"))
	g.opts.DimCache = cache

	w, h, ok := g.imageDims("static/assets/aa/shot.png")
	if !ok {
		t.Fatal("imageDims reported no dimensions for a valid PNG")
	}
	if w != 111 || h != 222 {
		t.Fatalf("imageDims = %dx%d, want the cached 111x222 (a decode would report 400x300)", w, h)
	}
}

// A changed file must be measured again rather than inheriting the old size.
func TestDimCacheInvalidatesWhenFileChanges(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "dims.json")
	rel := "static/assets/bb/shot.png"
	writePNG(t, dir, rel, 40, 30)

	g := newDimGenerator(t, dir, cachePath)
	if w, h, ok := g.imageDims(rel); !ok || w != 40 || h != 30 {
		t.Fatalf("first read = %dx%d ok=%t, want 40x30", w, h, ok)
	}
	if err := g.SaveDimCache(); err != nil {
		t.Fatalf("SaveDimCache: %v", err)
	}

	// Replace the asset with a smaller one, then make its mtime distinct so the
	// stat fingerprint cannot accidentally match.
	writePNG(t, dir, rel, 12, 9)
	newer := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, rel), newer, newer); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	g2 := newDimGenerator(t, dir, cachePath)
	if w, h, ok := g2.imageDims(rel); !ok || w != 12 || h != 9 {
		t.Fatalf("after replacement = %dx%d ok=%t, want the new 12x9", w, h, ok)
	}
}

// Sizes survive a save/load round trip, and a corrupt or foreign file is
// discarded rather than trusted.
func TestDimCacheRoundTripAndCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dims.json")
	c := LoadDimCache(path)
	c.store("static/assets/cc/a.jpg", 1234, 5678, 320, 213)
	c.store("static/assets/cc/b.jpg", 99, 99, 1200, 675)
	if err := c.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded := LoadDimCache(path)
	if got := loaded.Len(); got != 2 {
		t.Fatalf("loaded %d entries, want 2", got)
	}
	if w, h, ok := loaded.lookup("static/assets/cc/a.jpg", 1234, 5678); !ok || w != 320 || h != 213 {
		t.Fatalf("lookup = %dx%d ok=%t, want 320x213", w, h, ok)
	}
	// A different fingerprint must miss.
	if _, _, ok := loaded.lookup("static/assets/cc/a.jpg", 1235, 5678); ok {
		t.Fatal("lookup matched on a changed file size")
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if got := LoadDimCache(path).Len(); got != 0 {
		t.Fatalf("corrupt cache loaded %d entries, want 0", got)
	}

	// An empty path and a nil cache (--dim-cache=off) must be inert.
	if err := LoadDimCache("").Save(); err != nil {
		t.Fatalf("empty-path save: %v", err)
	}
	var none *DimCache
	if err := none.Save(); err != nil {
		t.Fatalf("nil cache save: %v", err)
	}
	if _, _, ok := none.lookup("x", 1, 1); ok {
		t.Fatal("nil cache returned a hit")
	}
}

// Rendering must benefit from the cache: with a warm cache the generator
// records nothing new, and an undecodable file reports no dimensions rather
// than failing.
func TestPreviewDimsUsesDimCache(t *testing.T) {
	dir := t.TempDir()
	rawURL := "https://example.com/shot.png"
	rel := ShardedAssetPath(rawURL)
	if rel == "" {
		t.Fatal("ShardedAssetPath returned nothing for a plain image URL")
	}
	writePNG(t, dir, rel, 640, 480)
	brokenURL := "https://example.com/broken.webp"
	brokenRel := ShardedAssetPath(brokenURL)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, brokenRel)), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, brokenRel), []byte("RIFFxxxxWEBPVP8 junk"), 0o644); err != nil {
		t.Fatalf("write webp: %v", err)
	}

	cache := LoadDimCache(filepath.Join(dir, "dims.json"))
	g := newDimGenerator(t, dir, "")
	g.opts.DimCache = cache

	if w, h, ok := g.previewDims(rawURL); !ok || w != 640 || h != 480 {
		t.Fatalf("previewDims = %dx%d ok=%t, want 640x480", w, h, ok)
	}
	if cache.Len() != 1 {
		t.Fatalf("cache holds %d entries after one preview, want 1", cache.Len())
	}
	if w, h, ok := g.previewDims(brokenURL); ok || w != 0 || h != 0 {
		t.Fatalf("undecodable webp reported %dx%d ok=%t, want no dimensions", w, h, ok)
	}
	if cache.Len() != 1 {
		t.Fatalf("undecodable file was cached (%d entries)", cache.Len())
	}
}
