package ssg

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/templates"
)

// GeneratorOptions configures the static site generator.
type GeneratorOptions struct {
	OutputDir string
	BaseURL   string
	// SiteURL is the absolute origin the site is served from, e.g.
	// https://links.lmorchard.com. Feeds, canonical links and the sitemap need
	// absolute URLs; without it they fall back to relative ones (feeds) or are
	// omitted (canonical, sitemap).
	SiteURL      string
	RecentLimit  int
	RSSLimit     int      // number of recent items to include in RSS feeds (default 15)
	Concurrency  int      // number of parallel worker goroutines (default runtime.NumCPU())
	SiteTitle    string   // site title for RSS feeds
	TemplatesDir string   // optional template directory override
	StaticDir    string   // optional static assets directory override
	PagesDir     string   // optional markdown custom pages directory (default: data/pages)
	AssetDirs    []string // optional local directories containing favicons and previews to sync
	ApiToken     string   // optional Linkding API token for downloading remote assets

	// DimCache remembers image sizes between builds. Without it every build
	// re-reads the header of every preview it renders.
	DimCache *DimCache
}
type Generator struct {
	opts      GeneratorOptions
	templates *templates.TemplateSet

	// snapshots maps a bookmark ID to the site-relative path of its downloaded
	// archived snapshot. Rendering only reads it, after Generate filled it in.
	snapshots map[int64]string

	written   atomic.Uint64
	unchanged atomic.Uint64

	// dims memoises preview image sizes; rendering runs on many goroutines.
	dims sync.Map

	// thumbs memoises generated preview thumbnails, filled before rendering.
	thumbs sync.Map
}

// NewGenerator initializes a new Generator.
func NewGenerator(opts GeneratorOptions) (*Generator, error) {
	if opts.OutputDir == "" {
		opts.OutputDir = "dist"
	}
	if opts.RecentLimit <= 0 {
		opts.RecentLimit = 50
	}
	if opts.RSSLimit <= 0 {
		opts.RSSLimit = 15
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = runtime.NumCPU()
	}
	if opts.SiteTitle == "" {
		opts.SiteTitle = "Bookmarks"
	}

	// If TemplatesDir not explicitly specified, auto-detect data/templates
	if opts.TemplatesDir == "" {
		defaultTmpl := filepath.Join("data", "templates")
		if stat, err := os.Stat(defaultTmpl); err == nil && stat.IsDir() {
			opts.TemplatesDir = defaultTmpl
		}
	}

	// If StaticDir not explicitly specified, auto-detect data/static
	if opts.StaticDir == "" {
		defaultStatic := filepath.Join("data", "static")
		if stat, err := os.Stat(defaultStatic); err == nil && stat.IsDir() {
			opts.StaticDir = defaultStatic
		}
	}
	if opts.PagesDir == "" {
		defaultPages := filepath.Join("data", "pages")
		if stat, err := os.Stat(defaultPages); err == nil && stat.IsDir() {
			opts.PagesDir = defaultPages
		}
	}

	// Load custom pages to populate navigation links in templates
	customPages, err := LoadPages(opts.PagesDir)
	if err != nil {
		return nil, fmt.Errorf("loading custom pages: %w", err)
	}

	navPages := make([]templates.NavPage, len(customPages))
	for i, cp := range customPages {
		navPages[i] = templates.NavPage{
			Title: cp.Title,
			Path:  cp.Path,
		}
	}

	g := &Generator{
		opts:      opts,
		snapshots: make(map[int64]string),
	}

	tmplSet, err := templates.LoadTemplates(opts.TemplatesDir, opts.BaseURL, opts.SiteURL, opts.SiteTitle, navPages, g.snapshotPath, g.previewDims, g.previewThumb)
	if err != nil {
		return nil, fmt.Errorf("loading templates: %w", err)
	}
	g.templates = tmplSet

	return g, nil
}

// snapshotPath reports the site-relative path of a bookmark's downloaded
// snapshot, or "" when it has none.
func (g *Generator) snapshotPath(bookmarkID int64) string {
	return g.snapshots[bookmarkID]
}

// absURL joins a site-relative path onto BaseURL and the site's origin, giving
// the absolute URL a crawler or feed reader needs. It returns "" when SiteURL
// is unknown, so callers can omit the tag rather than emit a wrong one.
func (g *Generator) absURL(rel string) string {
	if g.opts.SiteURL == "" {
		return ""
	}
	return strings.TrimRight(g.opts.SiteURL, "/") + FullURL(g.opts.BaseURL, rel)
}

// Build says what one Generate call renders.
type Build struct {
	// Scope picks the permalinks, months and tags to render; the zero Scope
	// renders every page. Home, archive, tag index, main feed, search, custom
	// pages and static assets are always rendered.
	Scope Scope

	// MergeHistory makes the search page also query the pagefind-history
	// bundle.
	MergeHistory bool

	// Prune removes the permalink, tag and month pages this build did not
	// render. Set it only when the build covers every page; an incremental
	// build renders a subset and would delete the rest.
	Prune bool

	// Snapshots maps a bookmark ID to the site-relative path of its archived
	// snapshot. The caller syncs them (SyncSnapshots) before deciding to build,
	// because the set is a build input, not something rendering discovers.
	Snapshots map[int64]string
}

// Rendered counts the scoped pages one build rendered.
type Rendered struct {
	Permalinks, Months, Tags int
}

// Generate renders the site into OutputDir, limited to what b selects.
func (g *Generator) Generate(bookmarks []linkding.Bookmark, b Build) (Rendered, error) {
	start := time.Now()
	g.written.Store(0)
	g.unchanged.Store(0)

	// Clean or ensure output directory exists
	if err := os.MkdirAll(g.opts.OutputDir, 0755); err != nil {
		return Rendered{}, fmt.Errorf("creating output dir: %w", err)
	}

	// 1. Copy static assets (CSS, JS, icons)
	log.Printf("Copying static assets to %s/static...", g.opts.OutputDir)
	if err := g.copyStaticAssets(); err != nil {
		return Rendered{}, fmt.Errorf("copying static assets: %w", err)
	}
	if err := g.writeFavicon(); err != nil {
		return Rendered{}, fmt.Errorf("writing favicon.ico: %w", err)
	}
	if err := g.syncThumbs(bookmarks); err != nil {
		return Rendered{}, fmt.Errorf("generating thumbnails: %w", err)
	}

	// 2. Build indexed data structures
	log.Printf("Indexing %d bookmarks across years, months, and tags...", len(bookmarks))
	idx := BuildIndex(bookmarks, g.opts.RecentLimit)
	log.Printf("Indexed %d years, %d months, and %d unique tags.", len(idx.Years), len(idx.Months), len(idx.Tags))
	sel := b.Scope.Select(idx)

	// Custom pages feed both the nav and the sitemap, so load them before
	// anything that lists the site's pages.
	customPages, err := LoadPages(g.opts.PagesDir)
	if err != nil {
		return Rendered{}, fmt.Errorf("loading custom pages: %w", err)
	}

	// 2b. Sync preview images and favicons for the selected bookmarks into
	// OutputDir/static; a previous full build already synced the rest.
	if err := SyncAssets(context.Background(), sel.Bookmarks, SyncOptions{
		OutputDir:   g.opts.OutputDir,
		AssetDirs:   g.opts.AssetDirs,
		ApiToken:    g.opts.ApiToken,
		Concurrency: g.opts.Concurrency,
	}); err != nil {
		log.Printf("Warning: asset sync encountered errors: %v", err)
	}

	// 2c. Attach the snapshots the caller already synced, so bookmark pages can
	// link to them locally.
	g.snapshots = b.Snapshots

	// 3. Render Home / Recent Bookmarks (index.html)
	log.Printf("Rendering recent bookmarks index (latest %d links)...", len(idx.Recent))
	if err := g.renderFile("index.html", g.templates.IndexTemplate, map[string]any{
		"Recent":      idx.Recent,
		"Total":       len(idx.AllBookmarks),
		"URLPath":     "",
		"OgType":      "website",
		"Description": fmt.Sprintf("%d bookmarks, most recent first.", len(idx.AllBookmarks)),
	}); err != nil {
		return Rendered{}, fmt.Errorf("rendering index: %w", err)
	}

	// 4. Render Timeline Archive (archive/index.html)
	log.Println("Rendering timeline archive overview...")
	if err := g.renderFile(filepath.Join("archive", "index.html"), g.templates.ArchiveTemplate, map[string]any{
		"Years":       idx.Years,
		"URLPath":     "archive/",
		"OgType":      "website",
		"Description": fmt.Sprintf("Every bookmark, month by month, across %d years.", len(idx.Years)),
	}); err != nil {
		return Rendered{}, fmt.Errorf("rendering archive: %w", err)
	}

	// 5. Render Month Archives (archive/YYYY/MM/index.html)
	log.Printf("Rendering %d monthly archive pages...", len(sel.Months))
	for _, m := range sel.Months {
		monthPath := filepath.Join("archive", fmt.Sprintf("%04d", m.Year), fmt.Sprintf("%02d", int(m.Month)), "index.html")
		if err := g.renderFile(monthPath, g.templates.MonthTemplate, map[string]any{
			"Month":       m,
			"URLPath":     m.Path,
			"OgType":      "website",
			"Description": fmt.Sprintf("%d bookmarks from %s %d.", len(m.Bookmarks), m.MonthName(), m.Year),
		}); err != nil {
			return Rendered{}, fmt.Errorf("rendering month %s: %w", m.Key, err)
		}
	}

	// 6. Render the tag directory. The vocabulary is unbounded, so it is split
	// across pages; every page carries the letter legend pointing at whichever
	// page a letter starts on.
	dirTags := sortTagsForDirectory(idx.Tags)
	indexPages := tagIndexPageCount(len(dirTags))
	letters := buildTagLetterLinks(dirTags)
	log.Printf("Rendering tag directory (%d tags across %d pages)...", len(dirTags), indexPages)
	for page := 1; page <= indexPages; page++ {
		start := (page - 1) * tagIndexPageSize
		end := start + tagIndexPageSize
		if end > len(dirTags) {
			end = len(dirTags)
		}
		var slice []*TagBucket
		if start < len(dirTags) {
			slice = dirTags[start:end]
		}
		urlPath := tagIndexPath(page)
		data := map[string]any{
			"Tags":        slice,
			"TotalTags":   len(dirTags),
			"Groups":      groupTagsByLetter(slice),
			"Letters":     letters,
			"Page":        page,
			"TotalPages":  indexPages,
			"URLPath":     urlPath,
			"OgType":      "website",
			"Description": fmt.Sprintf("%d tags across the bookmark collection.", len(idx.Tags)),
			"NoIndex":     page > 1,
		}
		if page > 1 {
			data["MetaTitle"] = fmt.Sprintf("%s - Tags (page %d)", g.opts.SiteTitle, page)
			data["PrevPath"] = tagIndexPath(page - 1)
		}
		if page < indexPages {
			data["NextPath"] = tagIndexPath(page + 1)
		}
		if err := g.renderFile(filepath.Join(filepath.FromSlash(urlPath), "index.html"), g.templates.TagsTemplate, data); err != nil {
			return Rendered{}, fmt.Errorf("rendering tag directory page %d: %w", page, err)
		}
	}

	log.Printf("Rendering %d tag detail pages and RSS feeds (using %d workers)...", len(sel.Tags), g.opts.Concurrency)
	if err := g.renderTagsParallel(sel.Tags); err != nil {
		return Rendered{}, fmt.Errorf("rendering tags parallel: %w", err)
	}

	// Overall Recent RSS feed (feed.xml)
	log.Printf("Generating main RSS feed (recent %d bookmarks)...", g.opts.RSSLimit)
	if err := g.writeRSS("feed.xml", g.opts.SiteTitle, "Recent bookmarks", idx.AllBookmarks); err != nil {
		return Rendered{}, fmt.Errorf("generating main RSS: %w", err)
	}

	// Discovery files. Both describe the whole collection, so every build
	// rewrites them even when it renders only the recent pages.
	if g.opts.SiteURL != "" {
		entries, err := SitemapEntries(idx, customPages)
		if err != nil {
			return Rendered{}, fmt.Errorf("building sitemap: %w", err)
		}
		content, err := RenderSitemap(entries, g.absURL)
		if err != nil {
			return Rendered{}, fmt.Errorf("rendering sitemap: %w", err)
		}
		if err := g.write(filepath.Join(g.opts.OutputDir, "sitemap.xml"), content); err != nil {
			return Rendered{}, fmt.Errorf("writing sitemap: %w", err)
		}
		log.Printf("Wrote sitemap.xml with %d URLs.", len(entries))
	}
	if err := g.write(filepath.Join(g.opts.OutputDir, "robots.txt"), RenderRobots(g.opts.SiteURL)); err != nil {
		return Rendered{}, fmt.Errorf("writing robots.txt: %w", err)
	}

	// 8. Render Sharded Individual Bookmark Permalinks concurrently
	log.Printf("Rendering %d individual sharded bookmark permalinks (using %d workers)...", len(sel.Bookmarks), g.opts.Concurrency)
	if err := g.renderBookmarksParallel(sel.Bookmarks); err != nil {
		return Rendered{}, fmt.Errorf("rendering bookmarks parallel: %w", err)
	}
	log.Println("Rendering search page...")
	if err := g.renderFile(filepath.Join("search", "index.html"), g.templates.SearchTemplate, map[string]any{
		"MergeHistory": b.MergeHistory,
		"URLPath":      "search/",
		"OgType":       "website",
		"Description":  "Search every bookmark by title, note, or URL.",
	}); err != nil {
		return Rendered{}, fmt.Errorf("rendering search page: %w", err)
	}

	// 10. Render Custom Markdown Pages (e.g. data/pages/about.md -> about/index.html)
	if len(customPages) > 0 {
		log.Printf("Rendering %d custom markdown page(s)...", len(customPages))
		for _, page := range customPages {
			pageRelPath := filepath.Join(page.Slug, "index.html")
			if err := g.renderFile(pageRelPath, g.templates.PageTemplate, map[string]any{
				"Page":        page,
				"URLPath":     page.Path,
				"OgType":      "article",
				"Description": page.Title,
			}); err != nil {
				return Rendered{}, fmt.Errorf("rendering custom page %s: %w", page.Slug, err)
			}
		}
	}

	if err := g.renderNotFound(idx); err != nil {
		return Rendered{}, err
	}

	if b.Prune {
		pruned, err := g.pruneStale(sel)
		if err != nil {
			return Rendered{}, fmt.Errorf("pruning stale pages: %w", err)
		}
		if pruned > 0 {
			log.Printf("Removed %d page directories this full build no longer renders.", pruned)
		}
	}

	elapsed := time.Since(start)
	totalPages := 1 /*index*/ + 1 /*archive*/ + len(sel.Months) + 1 /*tags*/ + len(sel.Tags) + len(sel.Bookmarks) + 1 /*search*/ + len(customPages)
	log.Printf("Static generation finished in %v: rendered %d HTML pages into %s; %d files written, %d left unchanged.",
		elapsed.Round(time.Millisecond), totalPages, g.opts.OutputDir, g.written.Load(), g.unchanged.Load())
	return Rendered{Permalinks: len(sel.Bookmarks), Months: len(sel.Months), Tags: len(sel.Tags)}, nil
}

// SearchPages lists the pages pagefind indexes, as slash-separated paths under
// the output directory: in recent, the permalinks of bookmarks s counts as
// recent and the custom pages; in history, the other permalinks.
func (g *Generator) SearchPages(bookmarks []linkding.Bookmark, s Scope) (recent, history []string, err error) {
	for _, b := range bookmarks {
		p := filepath.ToSlash(ShardedIDFilePath(b.ID))
		if s.IsRecent(b) {
			recent = append(recent, p)
		} else {
			history = append(history, p)
		}
	}
	pages, err := LoadPages(g.opts.PagesDir)
	if err != nil {
		return nil, nil, fmt.Errorf("loading custom pages: %w", err)
	}
	for _, p := range pages {
		recent = append(recent, p.Slug+"/index.html")
	}
	return recent, history, nil
}

func (g *Generator) renderFile(relPath string, tmpl *template.Template, data any) error {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
		return fmt.Errorf("executing template for %s: %w", relPath, err)
	}
	return g.write(filepath.Join(g.opts.OutputDir, relPath), buf.Bytes())
}

func (g *Generator) writeRSS(relPath, title, description string, bookmarks []linkding.Bookmark) error {
	// The channel link names the page the feed belongs to: the tag page for a
	// tag feed, the home page for the main one.
	feedDir := path.Dir(filepath.ToSlash(relPath))
	if feedDir == "." {
		feedDir = ""
	} else {
		feedDir += "/"
	}
	siteLink := g.absURL(feedDir)
	if siteLink == "" {
		siteLink = FullURL(g.opts.BaseURL, feedDir)
	}
	content, err := RenderRSS(RSSOptions{
		Title:       title,
		SiteLink:    siteLink,
		SelfLink:    g.absURL(relPath),
		Description: description,
		Bookmarks:   bookmarks,
		Limit:       g.opts.RSSLimit,
	})
	if err != nil {
		return err
	}
	return g.write(filepath.Join(g.opts.OutputDir, relPath), content)
}

// renderNotFound writes 404.html, which the web server serves for any request
// that matches no file. It is the only page a crawler must not index.
func (g *Generator) renderNotFound(idx *ArchiveIndex) error {
	recent := idx.Recent
	if len(recent) > 5 {
		recent = recent[:5]
	}
	if err := g.renderFile("404.html", g.templates.NotFoundTemplate, map[string]any{
		"Recent":      recent,
		"URLPath":     "",
		"OgType":      "website",
		"NoIndex":     true,
		"Description": "That page does not exist.",
	}); err != nil {
		return fmt.Errorf("rendering 404 page: %w", err)
	}
	return nil
}

// write records each output file through writeIfChanged and counts the result.
func (g *Generator) write(path string, content []byte) error {
	wrote, err := writeIfChanged(path, content)
	if err != nil {
		return err
	}
	if wrote {
		g.written.Add(1)
	} else {
		g.unchanged.Add(1)
	}
	return nil
}

func (g *Generator) renderTagsParallel(tags []*TagBucket) error {
	concurrency := g.opts.Concurrency
	if concurrency <= 0 {
		concurrency = runtime.NumCPU()
	}
	if concurrency > len(tags) {
		concurrency = len(tags)
	}

	ch := make(chan *TagBucket, len(tags))
	for _, tag := range tags {
		ch <- tag
	}
	close(ch)

	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex

	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for tag := range ch {
				tagSlug := SafeTagSlug(tag.Name)
				total := tagPageCount(len(tag.Bookmarks))

				// A tag can hold thousands of bookmarks, so it is split across
				// pages; the first keeps the tag's own path.
				for page := 1; page <= total; page++ {
					start := (page - 1) * tagPageSize
					end := start + tagPageSize
					if end > len(tag.Bookmarks) {
						end = len(tag.Bookmarks)
					}
					var slice []linkding.Bookmark
					if start < len(tag.Bookmarks) {
						slice = tag.Bookmarks[start:end]
					}

					urlPath := tagPagePath(tagSlug, page)
					data := map[string]any{
						"Tag":         tag,
						"Bookmarks":   slice,
						"Page":        page,
						"TotalPages":  total,
						"RSSLimit":    g.opts.RSSLimit,
						"URLPath":     urlPath,
						"FeedPath":    fmt.Sprintf("tags/%s/feed.xml", tagSlug),
						"MetaTitle":   fmt.Sprintf("%s - #%s", g.opts.SiteTitle, tag.Name),
						"OgType":      "website",
						"Description": fmt.Sprintf("%d bookmarks tagged #%s.", len(tag.Bookmarks), tag.Name),
						"NoIndex":     page > 1,
					}
					if page > 1 {
						data["MetaTitle"] = fmt.Sprintf("%s - #%s (page %d)", g.opts.SiteTitle, tag.Name, page)
					}
					if page > 1 {
						data["PrevPath"] = tagPagePath(tagSlug, page-1)
					}
					if page < total {
						data["NextPath"] = tagPagePath(tagSlug, page+1)
					}

					if err := g.renderFile(filepath.Join(filepath.FromSlash(urlPath), "index.html"), g.templates.TagDetailTemplate, data); err != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = fmt.Errorf("rendering tag %s page %d: %w", tag.Name, page, err)
						}
						errMu.Unlock()
						return
					}
				}

				// Tag RSS feed (tags/{tag}/feed.xml)
				tagFeedRel := filepath.Join("tags", tagSlug, "feed.xml")
				tagFeedTitle := fmt.Sprintf("%s - #%s", g.opts.SiteTitle, tag.Name)
				tagFeedDesc := fmt.Sprintf("Recent bookmarks tagged #%s", tag.Name)
				if err := g.writeRSS(tagFeedRel, tagFeedTitle, tagFeedDesc, tag.Bookmarks); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("generating tag RSS for %s: %w", tag.Name, err)
					}
					errMu.Unlock()
					return
				}
			}
		}()
	}

	wg.Wait()
	return firstErr
}

func (g *Generator) renderBookmarksParallel(bookmarks []linkding.Bookmark) error {
	total := len(bookmarks)
	if total == 0 {
		return nil
	}

	concurrency := g.opts.Concurrency
	if concurrency <= 0 {
		concurrency = runtime.NumCPU()
	}
	if concurrency > total {
		concurrency = total
	}

	ch := make(chan linkding.Bookmark, concurrency*4)
	go func() {
		for _, b := range bookmarks {
			ch <- b
		}
		close(ch)
	}()

	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex
	var processed uint64

	reportInterval := uint64(5000)
	if total < 5000 {
		reportInterval = 1000
	}

	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range ch {
				bmRelPath := ShardedIDFilePath(b.ID)
				if err := g.renderFile(bmRelPath, g.templates.BookmarkTemplate, map[string]any{
					"Bookmark":    b,
					"URLPath":     ShardedIDPath(b.ID),
					"MetaTitle":   b.DisplayTitle(),
					"OgType":      "article",
					"Description": metaDescription(b),
				}); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("rendering bookmark %d: %w", b.ID, err)
					}
					errMu.Unlock()
					return
				}

				n := atomic.AddUint64(&processed, 1)
				if n%reportInterval == 0 {
					percent := float64(n) / float64(total) * 100
					log.Printf("Rendered %d / %d permalinks (%.1f%%)...", n, total, percent)
				}
			}
		}()
	}

	wg.Wait()
	return firstErr
}

func (g *Generator) copyStaticAssets() error {
	targetDir := filepath.Join(g.opts.OutputDir, "static")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return fmt.Errorf("creating static target dir: %w", err)
	}

	// 1. If custom StaticDir exists on disk, copy from disk
	if g.opts.StaticDir != "" {
		if stat, err := os.Stat(g.opts.StaticDir); err == nil && stat.IsDir() {
			return filepath.WalkDir(g.opts.StaticDir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(g.opts.StaticDir, path)
				if err != nil {
					return err
				}
				destPath := filepath.Join(targetDir, rel)
				if d.IsDir() {
					return os.MkdirAll(destPath, 0755)
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				return g.write(destPath, content)
			})
		}
	}

	// 2. Otherwise copy from embedded FS
	staticSub, err := fs.Sub(templates.EmbeddedFS, "static")
	if err != nil {
		return fmt.Errorf("getting static sub-FS: %w", err)
	}

	return fs.WalkDir(staticSub, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		destPath := filepath.Join(targetDir, path)
		if d.IsDir() {
			return os.MkdirAll(destPath, 0755)
		}

		content, err := fs.ReadFile(staticSub, path)
		if err != nil {
			return err
		}
		return g.write(destPath, content)
	})
}

// metaDescription is the one-line summary a search engine or social card shows
// for a bookmark page: its note if it has one, otherwise the link description.
func metaDescription(b linkding.Bookmark) string {
	text := b.DisplayDescription()
	if b.Notes != "" {
		text = b.Notes
	}
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		text = b.URL
	}
	if len(text) > 200 {
		text = strings.TrimSpace(text[:199]) + "…"
	}
	return text
}
