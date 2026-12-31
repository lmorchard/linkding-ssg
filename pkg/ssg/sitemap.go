package ssg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// sitemapMaxURLs is the protocol's per-file limit; a collection larger than this
// needs a sitemap index, so refuse rather than emit an invalid file.
const sitemapMaxURLs = 50000

// Sitemap is the sitemaps.org 0.9 document.
type Sitemap struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []SitemapURL `xml:"url"`
}

// SitemapURL is one entry.
type SitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// SitemapEntries lists every page of the site as a path relative to the site
// root, with the newest modification date that page's content has (zero when
// unknown). It covers the whole collection, not the scope of one build: a
// sitemap that omitted the history would be worse than none. The search page
// is deliberately absent: it is a Pagefind shell with no crawlable content, and
// robots.txt disallows it.
func SitemapEntries(idx *ArchiveIndex, pages []CustomPage) ([]SitemapURL, error) {
	var entries []SitemapURL
	add := func(path, lastmod string) {
		entries = append(entries, SitemapURL{Loc: path, LastMod: lastmod})
	}

	add("", "")
	add("archive/", "")
	for page := 1; page <= tagIndexPageCount(len(idx.Tags)); page++ {
		add(tagIndexPath(page), "")
	}
	for _, y := range idx.Years {
		for _, m := range y.Months {
			add(m.Path, "")
		}
	}
	for _, t := range idx.Tags {
		pages := tagPageCount(len(t.Bookmarks))
		for page := 1; page <= pages; page++ {
			add(tagPagePath(SafeTagSlug(t.Name), page), "")
		}
	}
	for _, p := range pages {
		add(p.Path, "")
	}
	for _, b := range idx.AllBookmarks {
		lastmod := ""
		if date := b.Date(); !date.IsZero() && date.Year() > 1 {
			lastmod = date.UTC().Format("2006-01-02")
		}
		add(ShardedIDPath(b.ID), lastmod)
	}

	if len(entries) > sitemapMaxURLs {
		return nil, fmt.Errorf("sitemap needs %d URLs, over the %d limit of one file", len(entries), sitemapMaxURLs)
	}
	return entries, nil
}

// RenderSitemap renders the entries with absolute URLs, built by abs from a
// site-relative path.
func RenderSitemap(entries []SitemapURL, abs func(string) string) ([]byte, error) {
	doc := Sitemap{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	for _, e := range entries {
		doc.URLs = append(doc.URLs, SitemapURL{Loc: abs(e.Loc), LastMod: e.LastMod})
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encoding sitemap: %w", err)
	}
	buf.WriteString("\n")
	return buf.Bytes(), nil
}

// RenderRobots allows every crawler and, when the site URL is known, points at
// the sitemap, which crawlers only discover by convention or by this line.
func RenderRobots(siteURL string) []byte {
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	b.WriteString("Allow: /\n")
	b.WriteString("Disallow: /search/\n")
	if siteURL != "" {
		fmt.Fprintf(&b, "\nSitemap: %s/sitemap.xml\n", strings.TrimRight(siteURL, "/"))
	}
	return []byte(b.String())
}
