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

// tagFixture builds count bookmarks that all carry one tag, newest first.
func tagFixture(tag string, count int) []linkding.Bookmark {
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	bookmarks := make([]linkding.Bookmark, 0, count)
	for i := range count {
		bookmarks = append(bookmarks, linkding.Bookmark{
			ID:          int64(i + 1),
			URL:         fmt.Sprintf("https://example.com/%d", i+1),
			Title:       fmt.Sprintf("Bookmark %d", i+1),
			DateCreated: now.Add(-time.Duration(i) * time.Hour),
			TagNames:    []string{tag},
		})
	}
	return bookmarks
}

func generateWithTags(t *testing.T, bookmarks []linkding.Bookmark) string {
	t.Helper()
	out := t.TempDir()
	// The site URL is what turns the sitemap on; one test asserts its contents.
	g, err := NewGenerator(GeneratorOptions{OutputDir: out, RecentLimit: 10, SiteURL: "https://links.example.com"})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	if _, err := g.Generate(bookmarks, Build{}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return out
}

// TestGenerate_TagPagesArePaginated covers the page that motivated this: a tag
// on thousands of bookmarks used to render one 14 MB document.
func TestGenerate_TagPagesArePaginated(t *testing.T) {
	bookmarks := tagFixture("bigtag", tagPageSize*2+1)
	out := generateWithTags(t, bookmarks)

	first := filepath.Join(out, "tags", "bigtag", "index.html")
	body, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("reading first page: %v", err)
	}
	if got := strings.Count(string(body), "bookmark-card"); got != tagPageSize {
		t.Errorf("first page lists %d cards, want %d", got, tagPageSize)
	}
	if !strings.Contains(string(body), "Page 1 of 3") {
		t.Errorf("first page has no page indicator")
	}
	if strings.Contains(string(body), "Newer") {
		t.Errorf("first page links to a page before it")
	}
	if !strings.Contains(string(body), `href="/tags/bigtag/page/2/"`) {
		t.Errorf("first page does not link to page 2")
	}

	second := filepath.Join(out, "tags", "bigtag", "page", "2", "index.html")
	body, err = os.ReadFile(second)
	if err != nil {
		t.Fatalf("reading page 2: %v", err)
	}
	if got := strings.Count(string(body), "bookmark-card"); got != tagPageSize {
		t.Errorf("page 2 lists %d cards, want %d", got, tagPageSize)
	}

	last := filepath.Join(out, "tags", "bigtag", "page", "3", "index.html")
	body, err = os.ReadFile(last)
	if err != nil {
		t.Fatalf("reading page 3: %v", err)
	}
	if got := strings.Count(string(body), "bookmark-card"); got != 1 {
		t.Errorf("last page lists %d cards, want 1", got)
	}
	if strings.Contains(string(body), "Older") {
		t.Errorf("last page links past the end")
	}

	// Paginated pages must not compete with the tag page itself in an index.
	if !strings.Contains(string(body), `content="noindex"`) {
		t.Errorf("page 2+ is indexable")
	}
}

// TestGenerate_TagPageLinksAreAbsoluteWithinTheSite keeps a tag feed and the
// pager reachable from /tags/<slug>/page/<n>/, where a relative link would
// resolve under the page directory instead of the tag.
func TestGenerate_TagPageLinksAreAbsoluteWithinTheSite(t *testing.T) {
	out := generateWithTags(t, tagFixture("feedy", tagPageSize+1))
	body, err := os.ReadFile(filepath.Join(out, "tags", "feedy", "page", "2", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `href="/tags/feedy/feed.xml"`) {
		t.Errorf("tag feed link is not rooted at the tag")
	}
	if !strings.Contains(string(body), `href="/tags/feedy/"`) {
		t.Errorf("pager does not link back to the tag's first page")
	}
}

// TestGenerate_SitemapListsTagPages keeps every page of a paginated tag
// discoverable.
func TestGenerate_SitemapListsTagPages(t *testing.T) {
	out := generateWithTags(t, tagFixture("bigtag", tagPageSize*2))
	body, err := os.ReadFile(filepath.Join(out, "sitemap.xml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/tags/bigtag/", "/tags/bigtag/page/2/"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("sitemap is missing %s", want)
		}
	}
	if strings.Contains(string(body), "/tags/bigtag/page/3/") {
		t.Errorf("sitemap lists a page that was never rendered")
	}
}

// TestPrune_RemovesTagPagesPastTheEnd covers the stale pages a shrinking tag
// leaves behind: they would otherwise be published forever.
func TestPrune_RemovesTagPagesPastTheEnd(t *testing.T) {
	big := tagFixture("bigtag", tagPageSize*2)
	out := generateWithTags(t, big)

	// The tag loses most of its bookmarks; only one page should survive.
	small := big[:10]
	g, err := NewGenerator(GeneratorOptions{OutputDir: out, RecentLimit: 10})
	if err != nil {
		t.Fatalf("NewGenerator: %v", err)
	}
	if _, err := g.Generate(small, Build{Prune: true}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if _, err := os.Stat(filepath.Join(out, "tags", "bigtag", "page")); !os.IsNotExist(err) {
		t.Errorf("page directory for a single-page tag still exists (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(out, "tags", "bigtag", "index.html")); err != nil {
		t.Errorf("first page of the tag was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "tags", "bigtag", "feed.xml")); err != nil {
		t.Errorf("tag feed was removed: %v", err)
	}
}

// TestGenerate_TagWithoutBookmarksStillHasAPage keeps the page count honest at
// the boundary, so no tag renders zero pages.
func TestGenerate_TagWithoutBookmarksStillHasAPage(t *testing.T) {
	if got := tagPageCount(0); got != 1 {
		t.Errorf("tagPageCount(0) = %d, want 1", got)
	}
	if got := tagPageCount(tagPageSize); got != 1 {
		t.Errorf("tagPageCount(%d) = %d, want 1", tagPageSize, got)
	}
	if got := tagPageCount(tagPageSize + 1); got != 2 {
		t.Errorf("tagPageCount(%d) = %d, want 2", tagPageSize+1, got)
	}
}
