package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/pkg/storage"
)

func TestRunBuild_SkipUnchanged(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	bookmarks := []linkding.Bookmark{{
		ID:          1,
		URL:         "https://example.com/",
		Title:       "Example",
		TagNames:    []string{"dev"},
		DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC),
	}}
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", bookmarks); err != nil {
		t.Fatal(err)
	}
	args := []string{"--input", snapshot, "--output-dir", "dist", "--skip-unchanged"}
	index := filepath.Join("dist", "index.html")

	if err := runBuild(args); err != nil {
		t.Fatalf("first build: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(index, old, old); err != nil {
		t.Fatal(err)
	}
	modTime := func() time.Time {
		t.Helper()
		info, err := os.Stat(index)
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}

	// A fresh snapshot of the same bookmarks differs only in exported_at.
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", bookmarks); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args); err != nil {
		t.Fatalf("unchanged build: %v", err)
	}
	if !modTime().Equal(old) {
		t.Error("an unchanged build rewrote dist/index.html")
	}

	bookmarks[0].Title = "Edited"
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", bookmarks); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args); err != nil {
		t.Fatalf("changed build: %v", err)
	}
	if modTime().Equal(old) {
		t.Error("a changed snapshot did not rebuild")
	}

	// Without --skip-unchanged (as sync --force) the site is always rebuilt, so
	// a page removed from dist/ comes back even though nothing else changed.
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args[:len(args)-1]); err != nil {
		t.Fatalf("forced build: %v", err)
	}
	if _, err := os.Stat(index); err != nil {
		t.Errorf("a build without --skip-unchanged was skipped: %v", err)
	}
}
