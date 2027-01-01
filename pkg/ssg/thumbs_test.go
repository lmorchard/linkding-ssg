package ssg

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// writePreviewPNG puts a w×h PNG where SyncAssets would have cached it and
// returns the URL a bookmark would carry.
func writePreviewPNG(t *testing.T, out string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding png: %v", err)
	}
	name := "preview-test.png"
	rawURL := "http://linkding:9090/static/previews/" + name
	rel := ShardedAssetPath(rawURL)
	path := filepath.Join(out, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("writing preview: %v", err)
	}
	return rawURL
}

// A wide preview must be downscaled into a thumbnail the card points at, with
// the thumbnail's own dimensions in the attributes.
func TestGenerate_MakesAndUsesPreviewThumbnails(t *testing.T) {
	out := t.TempDir()
	previewURL := writePreviewPNG(t, out, 1200, 800)

	gen, err := NewGenerator(GeneratorOptions{OutputDir: out, PagesDir: filepath.Join(t.TempDir(), "none"), SiteTitle: "T", Concurrency: 2})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	bookmarks := []linkding.Bookmark{{
		ID: 1, URL: "https://example.com/a", Title: "A",
		PreviewImageURL: previewURL,
		DateAdded:       time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
	}}
	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	thumbRel := ShardedThumbPath(previewURL)
	thumbPath := filepath.Join(out, thumbRel)
	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatalf("thumbnail missing at %s: %v", thumbRel, err)
	}
	cfg, format, err := image.DecodeConfig(f)
	f.Close()
	if err != nil {
		t.Fatalf("decoding thumbnail: %v", err)
	}
	if format != "jpeg" {
		t.Errorf("thumbnail format = %q, want jpeg", format)
	}
	if cfg.Width != thumbWidth {
		t.Errorf("thumbnail width = %d, want %d", cfg.Width, thumbWidth)
	}
	if want := 800 * thumbWidth / 1200; cfg.Height != want {
		t.Errorf("thumbnail height = %d, want %d (aspect preserved)", cfg.Height, want)
	}

	srcInfo, err := os.Stat(filepath.Join(out, ShardedAssetPath(previewURL)))
	if err != nil {
		t.Fatal(err)
	}
	thumbInfo, err := os.Stat(thumbPath)
	if err != nil {
		t.Fatal(err)
	}
	if thumbInfo.Size() >= srcInfo.Size() {
		t.Errorf("thumbnail %d bytes is not smaller than the %d-byte original", thumbInfo.Size(), srcInfo.Size())
	}

	home, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatalf("reading index.html: %v", err)
	}
	html := string(home)
	if !strings.Contains(html, `src="/`+filepath.ToSlash(thumbRel)+`"`) {
		t.Errorf("card does not point at %s", thumbRel)
	}
	if !strings.Contains(html, `width="320" height="213"`) {
		t.Errorf("card lacks the thumbnail's own dimensions")
	}
	if strings.Contains(html, ShardedAssetPath(previewURL)) {
		t.Errorf("card still references the full-size preview")
	}
}

// A second build must reuse the thumbnail instead of re-encoding it.
func TestGenerate_ReusesExistingThumbnails(t *testing.T) {
	out := t.TempDir()
	previewURL := writePreviewPNG(t, out, 1200, 800)
	gen, err := NewGenerator(GeneratorOptions{OutputDir: out, PagesDir: filepath.Join(t.TempDir(), "none"), SiteTitle: "T", Concurrency: 2})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	bookmarks := []linkding.Bookmark{{
		ID: 1, URL: "https://example.com/a", Title: "A", PreviewImageURL: previewURL,
		DateAdded: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
	}}
	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("first Generate: %v", err)
	}
	thumbPath := filepath.Join(out, ShardedThumbPath(previewURL))
	first, err := os.Stat(thumbPath)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("second Generate: %v", err)
	}
	second, err := os.Stat(thumbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !second.ModTime().Equal(first.ModTime()) {
		t.Errorf("thumbnail was rewritten: %v → %v", first.ModTime(), second.ModTime())
	}
}

// An image this build cannot decode (webp) keeps the original file and no
// attributes, rather than a broken thumbnail reference.
func TestGenerate_UndecodablePreviewFallsBack(t *testing.T) {
	out := t.TempDir()
	name := "preview-test.webp"
	rawURL := "http://linkding:9090/static/previews/" + name
	rel := ShardedAssetPath(rawURL)
	path := filepath.Join(out, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("RIFF____WEBPVP8 "), 0o644); err != nil {
		t.Fatal(err)
	}

	gen, err := NewGenerator(GeneratorOptions{OutputDir: out, PagesDir: filepath.Join(t.TempDir(), "none"), SiteTitle: "T", Concurrency: 2})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	bookmarks := []linkding.Bookmark{{
		ID: 1, URL: "https://example.com/a", Title: "A", PreviewImageURL: rawURL,
		DateAdded: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
	}}
	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, ShardedThumbPath(rawURL))); !os.IsNotExist(err) {
		t.Error("a thumbnail was written for an undecodable preview")
	}
	home, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(home), `src="/`+filepath.ToSlash(rel)+`"`) {
		t.Errorf("card does not fall back to the original %s", rel)
	}
	if strings.Contains(string(home), fmt.Sprintf(`src="/%s" alt="" loading="lazy" width=`, filepath.ToSlash(rel))) {
		t.Error("fallback emitted dimensions for an undecodable image")
	}
}
