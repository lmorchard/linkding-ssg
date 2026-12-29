package ssg

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func TestWriteIfChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "page.html")

	wrote, err := writeIfChanged(path, []byte("one"))
	if err != nil || !wrote {
		t.Fatalf("new file: wrote=%v err=%v", wrote, err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	wrote, err = writeIfChanged(path, []byte("one"))
	if err != nil || wrote {
		t.Fatalf("same content: wrote=%v err=%v", wrote, err)
	}
	if info, _ := os.Stat(path); !info.ModTime().Equal(old) {
		t.Error("same content changed the modification time")
	}

	for _, content := range []string{"two", "longer"} {
		wrote, err = writeIfChanged(path, []byte(content))
		if err != nil || !wrote {
			t.Fatalf("%q: wrote=%v err=%v", content, wrote, err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("file holds %q, want %q", got, content)
		}
	}
}

func modTimes(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	times := map[string]time.Time{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		times[rel] = info.ModTime()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return times
}

// ageAll moves every file's modification time into the past, so a rewrite
// within the same second is still visible.
func ageAll(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for rel := range modTimes(t, dir) {
		if err := os.Chtimes(filepath.Join(dir, rel), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGenerate_LeavesUnchangedFilesAlone(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "dist")
	bookmarks := []linkding.Bookmark{
		{ID: 1001, URL: "https://example.com/one", Title: "One", TagNames: []string{"dev"},
			DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC)},
		{ID: 42, URL: "https://example.com/two", Title: "Two", TagNames: []string{"misc"},
			DateCreated: time.Date(2024, 1, 3, 10, 0, 0, 0, time.UTC)},
	}
	gen, err := NewGenerator(GeneratorOptions{OutputDir: outDir, PagesDir: filepath.Join(t.TempDir(), "none")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatal(err)
	}
	ageAll(t, outDir)
	before := modTimes(t, outDir)

	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatal(err)
	}
	if gen.written.Load() != 0 {
		t.Errorf("an identical rerun wrote %d files", gen.written.Load())
	}
	for rel, mtime := range modTimes(t, outDir) {
		if !mtime.Equal(before[rel]) {
			t.Errorf("identical rerun rewrote %s", rel)
		}
	}

	// Editing one bookmark rewrites the pages that show it and nothing else.
	bookmarks[0].Title = "One, edited"
	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatal(err)
	}
	changed := map[string]bool{}
	for rel, mtime := range modTimes(t, outDir) {
		if !mtime.Equal(before[rel]) {
			changed[filepath.ToSlash(rel)] = true
		}
	}
	for _, want := range []string{ShardedIDFilePath(1001), "index.html", "feed.xml", "tags/dev/index.html", "tags/dev/feed.xml"} {
		if !changed[filepath.ToSlash(want)] {
			t.Errorf("%s was not rewritten after its bookmark changed", want)
		}
	}
	for rel := range changed {
		if rel == filepath.ToSlash(ShardedIDFilePath(42)) || strings.HasPrefix(rel, "tags/misc/") || strings.HasPrefix(rel, "static/") {
			t.Errorf("%s was rewritten though nothing on it changed", rel)
		}
	}
}

func TestRenderRSS_LastBuildDateIsNewestItem(t *testing.T) {
	bookmarks := []linkding.Bookmark{
		{ID: 1, URL: "https://example.com/a", DateCreated: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)},
		{ID: 2, URL: "https://example.com/b", DateCreated: time.Date(2025, 6, 7, 8, 9, 10, 0, time.UTC)},
	}
	first, err := RenderRSS(RSSOptions{Title: "T", SiteLink: "https://example.com/", Description: "D", Bookmarks: bookmarks, Limit: 15})
	if err != nil {
		t.Fatal(err)
	}
	want := "<lastBuildDate>Sat, 07 Jun 2025 08:09:10 +0000</lastBuildDate>"
	if !strings.Contains(string(first), want) {
		t.Errorf("feed lacks %s:\n%s", want, first)
	}
	second, _ := RenderRSS(RSSOptions{Title: "T", SiteLink: "https://example.com/", Description: "D", Bookmarks: bookmarks, Limit: 15})
	if string(first) != string(second) {
		t.Error("the same bookmarks rendered different feeds")
	}

	empty, _ := RenderRSS(RSSOptions{Title: "T", SiteLink: "https://example.com/", Description: "D", Limit: 15})
	if strings.Contains(string(empty), "lastBuildDate") {
		t.Error("a feed with no dated items has a lastBuildDate")
	}
}
