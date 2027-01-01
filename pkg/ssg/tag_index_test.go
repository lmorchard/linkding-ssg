package ssg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func TestTagIndexPath_KeepsLaterPagesOutOfTheTagNamespace(t *testing.T) {
	if got := tagIndexPath(1); got != "tags/" {
		t.Fatalf("page 1 path = %q, want tags/", got)
	}
	// A tag may be named anything, including "all" or "page" — the live
	// vocabulary already has one named "all" — so every later page must live
	// somewhere no tag slug can reach.
	for _, page := range []int{2, 3, 40} {
		if got := tagIndexPath(page); strings.HasPrefix(got, "tags/") {
			t.Errorf("page %d path %q is inside tags/, where a tag name could collide", page, got)
		}
	}
	if got, want := tagIndexPath(2), "tags-index/page/2/"; got != want {
		t.Fatalf("page 2 path = %q, want %q", got, want)
	}
}

func TestTagLetter_GroupsAndAnchors(t *testing.T) {
	cases := map[string]string{
		"diy":               "D",
		"DIY":               "D",
		"imported:pinboard": "I",
		"2024":              "0-9",
		"☃":                 "#",
		"":                  "#",
	}
	for name, want := range cases {
		if got := tagLetter(name); got != want {
			t.Errorf("tagLetter(%q) = %q, want %q", name, got, want)
		}
	}
	for anchor, want := range map[string]string{"0-9": "letter-digits", "#": "letter-other", "D": "letter-d"} {
		if got := tagLetterAnchor(anchor); got != want {
			t.Errorf("tagLetterAnchor(%q) = %q, want %q", anchor, got, want)
		}
	}
}

// The directory must paginate, and the letter legend must point at the page
// where each letter actually starts.
func TestGenerate_TagDirectoryPaginatesWithLetterLegend(t *testing.T) {
	out := t.TempDir()
	gen, err := NewGenerator(GeneratorOptions{
		OutputDir:   out,
		PagesDir:    filepath.Join(t.TempDir(), "none"),
		SiteTitle:   "Test",
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}

	// 200 A tags, then enough B tags to spill past the first page.
	var bookmarks []linkding.Bookmark
	id := int64(0)
	add := func(name string) {
		id++
		bookmarks = append(bookmarks, linkding.Bookmark{
			ID:        id,
			URL:       fmt.Sprintf("https://example.com/%d", id),
			Title:     name,
			TagNames:  []string{name},
			DateAdded: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
		})
	}
	for i := range 200 {
		add(fmt.Sprintf("a%03d", i))
	}
	for i := range tagIndexPageSize {
		add(fmt.Sprintf("b%05d", i))
	}
	// C starts past the first page, so the legend has to cross pages for it.
	for i := range 5 {
		add(fmt.Sprintf("c%03d", i))
	}

	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	first, err := os.ReadFile(filepath.Join(out, "tags", "index.html"))
	if err != nil {
		t.Fatalf("reading tags/index.html: %v", err)
	}
	if got := strings.Count(string(first), `class="tag-pill"`); got != tagIndexPageSize {
		t.Errorf("page 1 lists %d tags, want %d", got, tagIndexPageSize)
	}
	if !strings.Contains(string(first), `id="letter-a"`) {
		t.Error("page 1 has no letter-a section")
	}
	if !strings.Contains(string(first), `href="/tags-index/page/2/#letter-c"`) {
		t.Error("legend does not point the C letters at the page they start on")
	}
	if !strings.Contains(string(first), `Page 1 of`) {
		t.Error("page 1 has no pager")
	}

	second, err := os.ReadFile(filepath.Join(out, "tags-index", "page", "2", "index.html"))
	if err != nil {
		t.Fatalf("reading page 2: %v", err)
	}
	if !strings.Contains(string(second), `id="letter-b"`) {
		t.Error("page 2 has no letter-b section")
	}
	if got := strings.Count(string(second), `class="tag-pill"`); got != len(bookmarks)-tagIndexPageSize {
		t.Errorf("page 2 lists %d tags, want %d", got, len(bookmarks)-tagIndexPageSize)
	}
}
