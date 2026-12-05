package pagefind

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writePage(t *testing.T, site, rel, word string) {
	t.Helper()
	path := filepath.Join(site, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	html := "<!DOCTYPE html><html><body><article data-pagefind-body><h1>" + word + "</h1><p>" + word + "</p></article></body></html>"
	if err := os.WriteFile(path, []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fragmentURLs decodes every fragment in a bundle and returns the page URLs.
func fragmentURLs(t *testing.T, bundle string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(bundle, "fragment"))
	if err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, e := range entries {
		f, err := os.Open(filepath.Join(bundle, "fragment", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(zr)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		var frag struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("pagefind_dcd")), &frag); err != nil {
			t.Fatalf("decoding fragment %s: %v", e.Name(), err)
		}
		urls = append(urls, frag.URL)
	}
	slices.Sort(urls)
	return urls
}

func assertNoScratch(t *testing.T, site string) {
	t.Helper()
	for _, dir := range []string{".pagefind-src", ".pagefind-out"} {
		if _, err := os.Stat(filepath.Join(site, dir)); err == nil {
			t.Errorf("%s was left behind", dir)
		}
	}
}

func pagesFixture(t *testing.T) (site, cache string) {
	t.Helper()
	site, cache = t.TempDir(), t.TempDir()
	writePage(t, site, "b/000/1/index.html", "alpha")
	writePage(t, site, "b/000/2/index.html", "beta")
	return site, cache
}

func TestIndexPages_IndexesOnlyListedPages(t *testing.T) {
	site, cache := pagesFixture(t)
	err := IndexPages(context.Background(), PagesOptions{
		SiteDir: site, Pages: []string{"b/000/1/index.html"}, Bundle: "pagefind-history", CacheDir: cache,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fragmentURLs(t, filepath.Join(site, "pagefind-history")), []string{"/b/000/1/"}; !slices.Equal(got, want) {
		t.Errorf("indexed %v, want %v", got, want)
	}
	assertNoScratch(t, site)
}

func TestIndexPages_ReplacesTheBundle(t *testing.T) {
	site, cache := pagesFixture(t)
	index := func(page string) {
		t.Helper()
		if err := IndexPages(context.Background(), PagesOptions{
			SiteDir: site, Pages: []string{page}, Bundle: "pagefind", CacheDir: cache,
		}); err != nil {
			t.Fatal(err)
		}
	}
	index("b/000/1/index.html")
	stale := filepath.Join(site, "pagefind", "stale")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	index("b/000/2/index.html")

	if got, want := fragmentURLs(t, filepath.Join(site, "pagefind")), []string{"/b/000/2/"}; !slices.Equal(got, want) {
		t.Errorf("indexed %v, want %v", got, want)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("a file from the previous bundle survived")
	}
	assertNoScratch(t, site)
}

func TestIndexPages_RefusesAnEmptyList(t *testing.T) {
	site, cache := pagesFixture(t)
	if err := IndexPages(context.Background(), PagesOptions{SiteDir: site, Bundle: "pagefind", CacheDir: cache}); err == nil {
		t.Fatal("an empty page list was accepted")
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Error("pagefind was prepared for an empty page list")
	}
}

func TestIndexPages_LeavesBundleOnFailure(t *testing.T) {
	site, cache := pagesFixture(t)
	if err := IndexPages(context.Background(), PagesOptions{
		SiteDir: site, Pages: []string{"b/000/1/index.html"}, Bundle: "pagefind", CacheDir: cache,
	}); err != nil {
		t.Fatal(err)
	}
	if err := IndexPages(context.Background(), PagesOptions{
		SiteDir: site, Pages: []string{"b/000/9/index.html"}, Bundle: "pagefind", CacheDir: cache,
	}); err == nil {
		t.Fatal("a missing page was accepted")
	}
	if got, want := fragmentURLs(t, filepath.Join(site, "pagefind")), []string{"/b/000/1/"}; !slices.Equal(got, want) {
		t.Errorf("after a failed run the bundle holds %v, want %v", got, want)
	}
	assertNoScratch(t, site)
}
