package ssg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func fingerprintFixture(t *testing.T) (GeneratorOptions, []linkding.Bookmark) {
	t.Helper()
	dir := t.TempDir()
	pagesDir := filepath.Join(dir, "pages")
	if err := os.MkdirAll(pagesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pagesDir, "about.md"), []byte("# About\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := GeneratorOptions{
		OutputDir:   filepath.Join(dir, "dist"),
		PagesDir:    pagesDir,
		SiteTitle:   "Links",
		Concurrency: 2,
	}
	bookmarks := []linkding.Bookmark{{
		ID:          1,
		URL:         "https://example.com/",
		Title:       "Example",
		TagNames:    []string{"dev"},
		DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC),
	}}
	return opts, bookmarks
}

func mustFingerprint(t *testing.T, opts GeneratorOptions, bookmarks []linkding.Bookmark, extra ...string) string {
	t.Helper()
	gen, err := NewGenerator(opts)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := gen.Fingerprint(bookmarks, extra...)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}

func TestFingerprint_StableForSameInputs(t *testing.T) {
	opts, bookmarks := fingerprintFixture(t)
	first := mustFingerprint(t, opts, bookmarks, "program=a")

	opts.Concurrency = 8
	opts.ApiToken = "secret"
	if got := mustFingerprint(t, opts, bookmarks, "program=a"); got != first {
		t.Errorf("concurrency and token changed the fingerprint")
	}
}

func TestFingerprint_ChangesWithEachInput(t *testing.T) {
	opts, bookmarks := fingerprintFixture(t)
	base := mustFingerprint(t, opts, bookmarks, "program=a")

	edited := append([]linkding.Bookmark(nil), bookmarks...)
	edited[0].Title = "Edited"
	if mustFingerprint(t, opts, edited, "program=a") == base {
		t.Error("an edited bookmark kept the fingerprint")
	}

	added := append(append([]linkding.Bookmark(nil), bookmarks...), linkding.Bookmark{ID: 2, URL: "https://example.org/"})
	if mustFingerprint(t, opts, added, "program=a") == base {
		t.Error("a new bookmark kept the fingerprint")
	}

	if mustFingerprint(t, opts, bookmarks, "program=b") == base {
		t.Error("a different program kept the fingerprint")
	}

	retitled := opts
	retitled.SiteTitle = "Other"
	if mustFingerprint(t, retitled, bookmarks, "program=a") == base {
		t.Error("a new site title kept the fingerprint")
	}

	if err := os.WriteFile(filepath.Join(opts.PagesDir, "about.md"), []byte("# About us\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if mustFingerprint(t, opts, bookmarks, "program=a") == base {
		t.Error("an edited page kept the fingerprint")
	}
}

func TestFingerprintFile_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := ReadFingerprint(dir); got != "" {
		t.Fatalf("missing file read as %q", got)
	}
	if err := WriteFingerprint(dir, "abc"); err != nil {
		t.Fatal(err)
	}
	if got := ReadFingerprint(dir); got != "abc" {
		t.Fatalf("read %q, want abc", got)
	}
	if err := ClearFingerprint(dir); err != nil {
		t.Fatal(err)
	}
	if err := ClearFingerprint(dir); err != nil {
		t.Fatalf("clearing twice: %v", err)
	}
	if got := ReadFingerprint(dir); got != "" {
		t.Fatalf("cleared file read as %q", got)
	}
}

func TestSiteFingerprint_IgnoresBookmarksButNotOverrides(t *testing.T) {
	opts, bookmarks := fingerprintFixture(t)
	opts.StaticDir = filepath.Join(t.TempDir(), "static")
	if err := os.MkdirAll(opts.StaticDir, 0o755); err != nil {
		t.Fatal(err)
	}
	site := func() string {
		t.Helper()
		gen, err := NewGenerator(opts)
		if err != nil {
			t.Fatal(err)
		}
		fp, err := gen.SiteFingerprint("program=a")
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}

	base := site()
	if site() != base {
		t.Fatal("the same options gave two site fingerprints")
	}
	if mustFingerprint(t, opts, bookmarks, "program=a") == base {
		t.Error("the full fingerprint equals the site fingerprint; bookmarks are not in it")
	}
	if err := os.WriteFile(filepath.Join(opts.StaticDir, "extra.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if site() == base {
		t.Error("a new static override kept the site fingerprint")
	}
}
