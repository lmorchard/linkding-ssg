package ssg

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func TestGenerator_Generate(t *testing.T) {
	tempDir := t.TempDir()
	outDir := filepath.Join(tempDir, "dist")

	bookmarks := []linkding.Bookmark{
		{
			ID:          1001,
			URL:         "https://example.com/one",
			Title:       "Sample One",
			Description: "First test bookmark",
			Notes:       "Some helpful notes",
			TagNames:    []string{"dev", "testing"},
			DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC),
		},
		{
			ID:          42,
			URL:         "https://example.com/two",
			Title:       "Sample Two",
			Description: "Second test bookmark",
			TagNames:    []string{"dev"},
			DateCreated: time.Date(2025, 5, 20, 10, 0, 0, 0, time.UTC),
		},
	}
	pagesDir := filepath.Join(tempDir, "pages")
	_ = os.MkdirAll(pagesDir, 0755)
	_ = os.WriteFile(filepath.Join(pagesDir, "about.md"), []byte("# About Us\n\nThis is the about page."), 0644)

	gen, err := NewGenerator(GeneratorOptions{
		OutputDir:   outDir,
		RecentLimit: 10,
		PagesDir:    pagesDir,
	})
	if err != nil {
		t.Fatalf("NewGenerator failed: %v", err)
	}

	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	// Verify static CSS was copied
	cssPath := filepath.Join(outDir, "static", "style.css")
	if _, err := os.Stat(cssPath); err != nil {
		t.Errorf("static/style.css missing: %v", err)
	}

	// Verify index.html exists and has content
	indexPath := filepath.Join(outDir, "index.html")
	indexBytes, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("reading index.html: %v", err)
	}
	if !strings.Contains(string(indexBytes), "Sample Two") {
		t.Errorf("index.html missing bookmark title 'Sample Two'")
	}

	// Verify timeline archive
	archivePath := filepath.Join(outDir, "archive", "index.html")
	if _, err := os.Stat(archivePath); err != nil {
		t.Errorf("archive/index.html missing: %v", err)
	}

	// Verify month archive (2025-05)
	monthPath := filepath.Join(outDir, "archive", "2025", "05", "index.html")
	if _, err := os.Stat(monthPath); err != nil {
		t.Errorf("archive/2025/05/index.html missing: %v", err)
	}

	// Verify tags
	tagPath := filepath.Join(outDir, "tags", "dev", "index.html")
	if _, err := os.Stat(tagPath); err != nil {
		t.Errorf("tags/dev/index.html missing: %v", err)
	}

	// Verify sharded bookmark permalinks
	// ID 42 -> b/000/42/index.html
	bm42Path := filepath.Join(outDir, "b", "000", "42", "index.html")
	bm42Bytes, err := os.ReadFile(bm42Path)
	if err != nil {
		t.Fatalf("b/000/42/index.html missing: %v", err)
	}
	if !strings.Contains(string(bm42Bytes), "data-pagefind-body") {
		t.Errorf("b/000/42/index.html missing data-pagefind-body attribute")
	}

	// ID 1001 -> b/001/1001/index.html
	bm1001Path := filepath.Join(outDir, "b", "001", "1001", "index.html")
	if _, err := os.Stat(bm1001Path); err != nil {
		t.Errorf("b/001/1001/index.html missing: %v", err)
	}

	// Verify search page exists
	searchPath := filepath.Join(outDir, "search", "index.html")
	if _, err := os.Stat(searchPath); err != nil {
		t.Errorf("search/index.html missing: %v", err)
	}

	// Verify custom about page was generated
	aboutPath := filepath.Join(outDir, "about", "index.html")
	aboutBytes, err := os.ReadFile(aboutPath)
	if err != nil {
		t.Errorf("about/index.html missing: %v", err)
	} else {
		if !strings.Contains(string(aboutBytes), "This is the about page.") {
			t.Errorf("about page missing content")
		}
	}

	// Verify index.html links to custom page in header
	if !strings.Contains(string(indexBytes), `<a href="/about/">About Us</a>`) {
		t.Errorf("header missing link to custom page About Us: %s", string(indexBytes))
	}
}

func TestGenerate_ScopedBuildLeavesHistoryAlone(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "dist")
	day := func(m time.Month, d int) time.Time { return time.Date(2025, m, d, 12, 0, 0, 0, time.UTC) }
	bookmarks := []linkding.Bookmark{
		{ID: 1, URL: "https://old.example/", Title: "Old", TagNames: []string{"old-only", "shared"}, DateCreated: day(time.January, 10)},
		{ID: 2, URL: "https://mid.example/", Title: "Mid", TagNames: []string{"mid-only"}, DateCreated: day(time.March, 10)},
		{ID: 3, URL: "https://recent.example/", Title: "Recent", TagNames: []string{"shared"}, DateCreated: day(time.June, 10)},
	}
	gen, err := NewGenerator(GeneratorOptions{OutputDir: outDir, PagesDir: filepath.Join(t.TempDir(), "none")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatal(err)
	}
	// Pages a scoped build must not render are removed, so rendering them
	// would show; an unchanged page would otherwise keep its mtime anyway.
	history := []string{"b/000/1/index.html", "b/000/2/index.html", "archive/2025/01/index.html", "tags/old-only/index.html", "tags/mid-only/index.html"}
	for _, rel := range history {
		if err := os.Remove(filepath.Join(outDir, filepath.FromSlash(rel))); err != nil {
			t.Fatal(err)
		}
	}

	bookmarks = append(bookmarks, linkding.Bookmark{ID: 4, URL: "https://newer.example/", Title: "Newer",
		TagNames: []string{"shared"}, DateCreated: day(time.June, 20)})
	got, err := gen.Generate(bookmarks, Build{Scope: Scope{Boundary: day(time.June, 1)}})
	if err != nil {
		t.Fatal(err)
	}
	// Permalinks 3 and 4; June and its Prev, March; the one tag they share.
	if want := (Rendered{Permalinks: 2, Months: 2, Tags: 1}); got != want {
		t.Errorf("rendered %+v, want %+v", got, want)
	}
	for _, rel := range history {
		if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(rel))); err == nil {
			t.Errorf("%s was rendered by a scoped build", rel)
		}
	}
	for _, rel := range []string{"b/000/4/index.html", "tags/shared/index.html", "archive/2025/06/index.html", "index.html"} {
		content, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "Newer") {
			t.Errorf("%s does not show the new bookmark", rel)
		}
	}
}

func TestGenerate_SearchPageMergesHistoryOnlyWhenAsked(t *testing.T) {
	bookmarks := []linkding.Bookmark{{ID: 1, URL: "https://example.com/", Title: "One", DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC)}}
	search := func(b Build) string {
		t.Helper()
		outDir := filepath.Join(t.TempDir(), "dist")
		gen, err := NewGenerator(GeneratorOptions{OutputDir: outDir, PagesDir: filepath.Join(t.TempDir(), "none")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gen.Generate(bookmarks, b); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(outDir, "search", "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}

	// html/template writes "/" as "\/" inside script strings, so match without slashes.
	merged := search(Build{MergeHistory: true})
	for _, want := range []string{"configureInstance", `<template id="search-ui">`, "mergeIndex", "pagefind-history"} {
		if !strings.Contains(merged, want) {
			t.Errorf("merging search page lacks %q", want)
		}
	}
	single := search(Build{})
	for _, want := range []string{"configureInstance", `<template id="search-ui">`} {
		if !strings.Contains(single, want) {
			t.Errorf("single-index search page lacks %q", want)
		}
	}
	for _, unwanted := range []string{"mergeIndex", "pagefind-history"} {
		if strings.Contains(single, unwanted) {
			t.Errorf("single-index search page mentions %q", unwanted)
		}
	}
}

func TestSearchPages_SplitsByScope(t *testing.T) {
	pagesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pagesDir, "about.md"), []byte("# About\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gen, err := NewGenerator(GeneratorOptions{OutputDir: t.TempDir(), PagesDir: pagesDir})
	if err != nil {
		t.Fatal(err)
	}
	boundary := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	bookmarks := []linkding.Bookmark{
		{ID: 1, DateCreated: boundary.AddDate(0, -3, 0)},
		{ID: 2, DateCreated: boundary.AddDate(0, 0, 3)},
	}

	recent, history, err := gen.SearchPages(bookmarks, Scope{Boundary: boundary})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b/000/2/index.html", "about/index.html"}; !slices.Equal(recent, want) {
		t.Errorf("recent = %v, want %v", recent, want)
	}
	if want := []string{"b/000/1/index.html"}; !slices.Equal(history, want) {
		t.Errorf("history = %v, want %v", history, want)
	}

	recent, history, err = gen.SearchPages(bookmarks, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 3 || len(history) != 0 {
		t.Errorf("zero scope: recent %v, history %v; want all three recent", recent, history)
	}
}
