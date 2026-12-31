package ssg

import (
	"bytes"
	"encoding/xml"
	"image"
	png "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// generateWithSiteURL renders a small site with an absolute origin and returns
// its output directory.
func generateWithSiteURL(t *testing.T) string {
	t.Helper()
	outDir := filepath.Join(t.TempDir(), "dist")
	gen, err := NewGenerator(GeneratorOptions{
		OutputDir:   outDir,
		PagesDir:    filepath.Join(t.TempDir(), "none"),
		SiteURL:     "https://links.example.com",
		SiteTitle:   "Links",
		RecentLimit: 5,
	})
	if err != nil {
		t.Fatalf("NewGenerator failed: %v", err)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	bookmarks := []linkding.Bookmark{
		{ID: 42, URL: "https://example.com/a", Title: "Alpha", DateCreated: now, TagNames: []string{"go"}},
		{ID: 1001, URL: "https://example.com/b", Title: "Beta", DateCreated: now.AddDate(0, -1, 0)},
	}
	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	return outDir
}

func TestGenerate_SitemapListsEveryPage(t *testing.T) {
	outDir := generateWithSiteURL(t)

	data, err := os.ReadFile(filepath.Join(outDir, "sitemap.xml"))
	if err != nil {
		t.Fatalf("sitemap not written: %v", err)
	}
	var doc Sitemap
	if err := xml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("sitemap is not valid XML: %v", err)
	}

	locs := make(map[string]bool, len(doc.URLs))
	for _, u := range doc.URLs {
		if !strings.HasPrefix(u.Loc, "https://links.example.com/") {
			t.Errorf("sitemap URL %q is not absolute", u.Loc)
		}
		locs[u.Loc] = true
	}
	for _, want := range []string{
		"https://links.example.com/",
		"https://links.example.com/archive/",
		"https://links.example.com/tags/",
		"https://links.example.com/tags/go/",
		"https://links.example.com/archive/2026/12/",
		"https://links.example.com/b/000/42/",
		"https://links.example.com/b/001/1001/",
	} {
		if !locs[want] {
			t.Errorf("sitemap is missing %s", want)
		}
	}
}

func TestGenerate_NoSiteURLWritesNoSitemap(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "dist")
	gen, err := NewGenerator(GeneratorOptions{
		OutputDir: outDir,
		PagesDir:  filepath.Join(t.TempDir(), "none"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Generate([]linkding.Bookmark{{ID: 1, URL: "https://e.com", Title: "x", DateCreated: time.Now()}}, Build{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "sitemap.xml")); !os.IsNotExist(err) {
		t.Error("a sitemap was written without a site URL, so its locations could not be absolute")
	}
	robots, err := os.ReadFile(filepath.Join(outDir, "robots.txt"))
	if err != nil {
		t.Fatalf("robots.txt not written: %v", err)
	}
	if strings.Contains(string(robots), "Sitemap:") {
		t.Error("robots.txt points at a sitemap that was not written")
	}
}

func TestGenerate_RobotsPointsAtSitemap(t *testing.T) {
	outDir := generateWithSiteURL(t)
	robots, err := os.ReadFile(filepath.Join(outDir, "robots.txt"))
	if err != nil {
		t.Fatalf("robots.txt not written: %v", err)
	}
	if want := "Sitemap: https://links.example.com/sitemap.xml"; !strings.Contains(string(robots), want) {
		t.Errorf("robots.txt lacks %q:\n%s", want, robots)
	}
}

func TestGenerate_NotFoundPageIsNoIndex(t *testing.T) {
	outDir := generateWithSiteURL(t)
	page, err := os.ReadFile(filepath.Join(outDir, "404.html"))
	if err != nil {
		t.Fatalf("404.html not written: %v", err)
	}
	if !strings.Contains(string(page), `content="noindex"`) {
		t.Error("404 page is indexable")
	}
	if strings.Contains(string(page), `rel="canonical"`) {
		t.Error("404 page claims a canonical URL")
	}
	if !strings.Contains(string(page), "/search/") {
		t.Error("404 page offers no way out")
	}
}

func TestGenerate_MetaTagsNameThePage(t *testing.T) {
	outDir := generateWithSiteURL(t)

	page, err := os.ReadFile(filepath.Join(outDir, "b", "000", "42", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{
		`<meta name="description"`,
		`content="Alpha"`,
		`<link rel="canonical" href="https://links.example.com/b/000/42/">`,
		`<meta property="og:type" content="article">`,
		`<meta property="og:url" content="https://links.example.com/b/000/42/">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("bookmark page lacks %s", want)
		}
	}
}

func TestGenerate_FeedsCarryAbsoluteSelfLink(t *testing.T) {
	outDir := generateWithSiteURL(t)

	for _, rel := range []string{"feed.xml", filepath.Join("tags", "go", "feed.xml")} {
		data, err := os.ReadFile(filepath.Join(outDir, rel))
		if err != nil {
			t.Fatalf("%s not written: %v", rel, err)
		}
		// The feed must be well-formed, and must name itself and the site
		// absolutely. Text assertions, because encoding/xml resolves prefixes
		// to URLs on decode, which the writer's tag cannot mirror.
		var any struct{}
		if err := xml.Unmarshal(data, &any); err != nil {
			t.Fatalf("%s is not valid XML: %v", rel, err)
		}
		html := string(data)
		// The channel link names the feed's own page: the tag page for a tag
		// feed, the root for the main feed.
		wantLink := "https://links.example.com/" + filepath.ToSlash(filepath.Dir(rel)) + "/"
		if filepath.Dir(rel) == "." {
			wantLink = "https://links.example.com/"
		}
		if !strings.Contains(html, "<link>"+wantLink+"</link>") {
			t.Errorf("%s channel link is not %s", rel, wantLink)
		}
		self := "https://links.example.com/" + filepath.ToSlash(rel)
		if !strings.Contains(html, `xmlns:atom="http://www.w3.org/2005/Atom"`) {
			t.Errorf("%s omits the atom namespace", rel)
		}
		if !strings.Contains(html, `href="`+self+`" rel="self"`) {
			t.Errorf("%s has no atom:link self reference to %s", rel, self)
		}
	}
}

func TestGenerate_RequestsNothingFromThirdParties(t *testing.T) {
	outDir := generateWithSiteURL(t)

	// The design package hardcodes Gravatar for the avatar and every icon size.
	// One unreplaced reference is one request off-site, so scan every generated
	// page rather than a sample.
	var offenders int
	err := filepath.WalkDir(outDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(body), "gravatar.com") {
			if offenders == 0 {
				t.Errorf("%s still references gravatar.com", path)
			}
			offenders++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking output: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "static", "avatar", "avatar.png")); err != nil {
		t.Errorf("local avatar not published: %v", err)
	}
}

func TestGenerate_WritesFaviconICO(t *testing.T) {
	outDir := generateWithSiteURL(t)
	ico, err := os.ReadFile(filepath.Join(outDir, "favicon.ico"))
	if err != nil {
		t.Fatalf("favicon.ico not written: %v", err)
	}
	// Header: reserved 0, type 1 (icon), one image. A PNG served at this path
	// would fail the type, and a 16-byte header would fail the count.
	if len(ico) < 22 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 || ico[4] != 1 || ico[5] != 0 {
		t.Fatalf("favicon.ico has no valid ICO header: % x", ico[:min(len(ico), 8)])
	}
	payload := ico[22:]
	if !bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("favicon.ico payload is not the embedded PNG")
	}
}

func TestGenerate_SitemapOmitsSearchPage(t *testing.T) {
	outDir := generateWithSiteURL(t)
	sitemap, err := os.ReadFile(filepath.Join(outDir, "sitemap.xml"))
	if err != nil {
		t.Fatalf("sitemap.xml not written: %v", err)
	}
	if strings.Contains(string(sitemap), "/search/") {
		t.Error("sitemap submits the Pagefind shell, which has no crawlable content")
	}
	robots, err := os.ReadFile(filepath.Join(outDir, "robots.txt"))
	if err != nil {
		t.Fatalf("robots.txt not written: %v", err)
	}
	if !strings.Contains(string(robots), "Disallow: /search/") {
		t.Errorf("robots.txt does not disallow the search page:\n%s", robots)
	}
}

func TestGenerate_PreviewImageCarriesItsSize(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "dist")

	// A real 3x2 PNG on disk, at the path the card's src resolves to, so the
	// assertion is against the decoder rather than a hand-written number.
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding test png: %v", err)
	}
	const previewURL = "https://example.com/preview.png"
	rel := ShardedAssetPath(previewURL)
	assetPath := filepath.Join(outDir, rel)
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(assetPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	gen, err := NewGenerator(GeneratorOptions{OutputDir: outDir, PagesDir: filepath.Join(t.TempDir(), "none"), RecentLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	bookmarks := []linkding.Bookmark{{
		ID: 42, URL: "https://example.com/a", Title: "A", PreviewImageURL: previewURL,
		DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC),
	}}
	if _, err := gen.Generate(bookmarks, Build{}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	page, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `width="3" height="2"`) {
		t.Errorf("preview image carries no intrinsic size; without it the card shifts as the image loads:\n%s",
			firstMatch(string(page), `alt=""`))
	}
}

// firstMatch returns a window around the first occurrence of marker, for a
// readable failure message.
func firstMatch(s, marker string) string {
	i := strings.Index(s, marker)
	if i < 0 {
		return "(marker not found)"
	}
	end := min(len(s), i+120)
	return s[max(0, i-60):end]
}
