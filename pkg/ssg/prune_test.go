package ssg

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func pruneBookmarks() []linkding.Bookmark {
	return []linkding.Bookmark{
		{ID: 1, URL: "https://example.com/one", Title: "One", TagNames: []string{"alpha"}, DateCreated: time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)},
		{ID: 2, URL: "https://example.com/two", Title: "Two", TagNames: []string{"beta"}, DateCreated: time.Date(2025, 2, 10, 12, 0, 0, 0, time.UTC)},
	}
}

// pruneGenerator builds a site into a fresh temp dir and returns it.
func pruneGenerator(t *testing.T) (*Generator, string) {
	t.Helper()
	outDir := filepath.Join(t.TempDir(), "dist")
	gen, err := NewGenerator(GeneratorOptions{OutputDir: outDir, PagesDir: filepath.Join(t.TempDir(), "none")})
	if err != nil {
		t.Fatalf("NewGenerator failed: %v", err)
	}
	return gen, outDir
}

func requirePath(t *testing.T, outDir, rel string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(outDir, rel))
	if want && err != nil {
		t.Errorf("%s should exist: %v", rel, err)
	}
	if !want && err == nil {
		t.Errorf("%s should have been removed", rel)
	}
}

func TestGenerate_FullBuildPrunesPagesItNoLongerRenders(t *testing.T) {
	gen, outDir := pruneGenerator(t)
	if _, err := gen.Generate(pruneBookmarks(), Build{Prune: true}); err != nil {
		t.Fatalf("first build: %v", err)
	}
	for _, rel := range []string{"b/000/1/index.html", "b/000/2/index.html", "tags/alpha/index.html", "tags/beta/index.html", "archive/2025/01/index.html", "archive/2025/02/index.html"} {
		requirePath(t, outDir, rel, true)
	}

	// The second build no longer sees bookmark 2: its permalink, its tag and the
	// February page must go, while everything else stays.
	if _, err := gen.Generate(pruneBookmarks()[:1], Build{Prune: true}); err != nil {
		t.Fatalf("second build: %v", err)
	}
	for _, rel := range []string{"b/000/2", "tags/beta", "archive/2025/02"} {
		requirePath(t, outDir, rel, false)
	}
	for _, rel := range []string{"b/000/1/index.html", "tags/alpha/index.html", "archive/2025/01/index.html", "static/style.css"} {
		requirePath(t, outDir, rel, true)
	}
}

func TestGenerate_IncrementalBuildKeepsPagesItDoesNotRender(t *testing.T) {
	gen, outDir := pruneGenerator(t)
	if _, err := gen.Generate(pruneBookmarks(), Build{Prune: true}); err != nil {
		t.Fatalf("first build: %v", err)
	}

	// An incremental build renders a scope, not every page, so it must not prune.
	b := Build{Scope: Scope{Boundary: time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)}}
	if _, err := gen.Generate(pruneBookmarks()[:1], b); err != nil {
		t.Fatalf("incremental build: %v", err)
	}
	requirePath(t, outDir, "b/000/2/index.html", true)
	requirePath(t, outDir, "tags/beta/index.html", true)
}

// A vocabulary that shrinks must not leave later directory pages behind.
func TestPrune_RemovesStaleTagDirectoryPages(t *testing.T) {
	out := t.TempDir()
	stale := filepath.Join(out, "tags-index", "page", "7")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "index.html"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(out, "tags-index", "page", "2")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}

	gen, err := NewGenerator(GeneratorOptions{OutputDir: out, PagesDir: filepath.Join(t.TempDir(), "none")})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	// 1001 tags needs two pages, so page 2 stays and page 7 goes.
	tags := make([]*TagBucket, 0, tagIndexPageSize+1)
	for i := range tagIndexPageSize + 1 {
		tags = append(tags, &TagBucket{Name: fmt.Sprintf("t%05d", i)})
	}
	pruned, err := gen.pruneStale(Selection{Tags: tags})
	if err != nil {
		t.Fatalf("prunePages: %v", err)
	}
	if pruned != 1 {
		t.Errorf("pruned %d directories, want 1", pruned)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale directory page 7 survived")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("live directory page 2 was removed: %v", err)
	}
}
