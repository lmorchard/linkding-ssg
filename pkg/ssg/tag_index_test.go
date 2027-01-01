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

// ArchiveIndex sorts tags by bookmark count, which interleaves letters. The
// directory must re-order them: one section per letter, alphabetical within,
// and no section id repeated on a page.
func TestGenerate_TagDirectoryGroupsByLetterFromCountOrderedInput(t *testing.T) {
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

	// Counts interleave the letters: w1, b3, w2, a4, b1, a2.
	plan := []struct {
		name  string
		count int
	}{
		{"whiskey", 1}, {"bravo", 3}, {"walnut", 2}, {"apple", 4}, {"butter", 1}, {"avocado", 2},
	}
	var bookmarks []linkding.Bookmark
	id := int64(0)
	for _, p := range plan {
		for range p.count {
			id++
			bookmarks = append(bookmarks, linkding.Bookmark{
				ID:        id,
				URL:       fmt.Sprintf("https://example.com/%d", id),
				Title:     p.name,
				TagNames:  []string{p.name},
				DateAdded: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
			})
		}
	}

	if _, err := gen.Generate(bookmarks, Build{Prune: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	page, err := os.ReadFile(filepath.Join(out, "tags", "index.html"))
	if err != nil {
		t.Fatalf("reading tags/index.html: %v", err)
	}
	html := string(page)

	if got := strings.Count(html, `id="letter-a"`); got != 1 {
		t.Errorf("letter-a section appears %d times, want 1", got)
	}
	if got := strings.Count(html, `id="letter-b"`); got != 1 {
		t.Errorf("letter-b section appears %d times, want 1", got)
	}

	// Order: A group before B group before W group, alphabetical inside A.
	ia := strings.Index(html, `id="letter-a"`)
	ib := strings.Index(html, `id="letter-b"`)
	iw := strings.Index(html, `id="letter-w"`)
	if !(ia >= 0 && ia < ib && ib < iw) {
		t.Errorf("sections out of order: a=%d b=%d w=%d", ia, ib, iw)
	}
	if ai, wi := strings.Index(html, "#apple"), strings.Index(html, "#avocado"); ai < 0 || wi < 0 || ai > wi {
		t.Errorf("A section is not alphabetical: apple=%d avocado=%d", ai, wi)
	}

	// One legend entry per letter, with the real counts.
	if got := strings.Count(html, `class="tag-legend-link"`); got != 3 {
		t.Errorf("legend has %d entries, want 3 (A, B, W)", got)
	}
	if !strings.Contains(html, `<span>A</span>`) || !strings.Contains(html, `<span class="count">2</span>`) {
		t.Error("legend lost the letter counts")
	}

	// The header must report the collection, not the page.
	if !strings.Contains(html, "6 tags found") {
		t.Error("header does not report the total tag count")
	}
}
