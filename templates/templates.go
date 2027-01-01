package templates

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	design "github.com/lmorchard/outpost-design"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

var notesMarkdownParser = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(
		html.WithUnsafe(),
	),
)

func renderNotesMarkdown(content string) template.HTML {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := notesMarkdownParser.Convert([]byte(trimmed), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(content))
	}
	return template.HTML(buf.String())
}

//go:embed static/* html/*
var EmbeddedFS embed.FS

// TemplateSet manages parsed HTML templates.
type TemplateSet struct {
	IndexTemplate     *template.Template
	ArchiveTemplate   *template.Template
	MonthTemplate     *template.Template
	TagsTemplate      *template.Template
	TagDetailTemplate *template.Template
	BookmarkTemplate  *template.Template
	SearchTemplate    *template.Template
	PageTemplate      *template.Template
	NotFoundTemplate  *template.Template
}

// NavPage is a lightweight representation of custom pages for navigation links.
type NavPage struct {
	Title string
	Path  string
}

func funcMap(baseURL string, siteURL string, siteTitle string, snapshotPath func(int64) string, assetDims func(string) (int, int, bool), assetThumb func(string) (string, int, int, bool)) template.FuncMap {
	if siteTitle == "" {
		siteTitle = "Bookmarks"
	}
	cleanBase := strings.TrimRight(baseURL, "/")
	relURL := func(target string) string {
		target = strings.TrimLeft(target, "/")
		if cleanBase == "" {
			return "/" + target
		}
		return cleanBase + "/" + target
	}
	assetURL := func(rawURL string) string {
		if rawURL == "" {
			return ""
		}
		u, err := url.Parse(rawURL)
		fn := filepath.Base(rawURL)
		if err == nil {
			fn = filepath.Base(u.Path)
		}
		hash := sha256.Sum256([]byte(fn))
		prefix := hex.EncodeToString(hash[:1])
		return relURL(fmt.Sprintf("static/assets/%s/%s", prefix, fn))
	}
	return template.FuncMap{
		"designCSS": func() template.CSS {
			return design.CSS()
		},
		"designMazeJS": func() template.JS {
			return design.MazeJS()
		},
		"outpostNav": func() template.HTML {
			return design.OutpostNav("links")
		},
		"siteBranding": func() template.HTML {
			return template.HTML(localizeAvatar(string(design.SiteBranding("links", siteTitle, relURL("/")))))
		},
		"favicon": func() template.HTML {
			return template.HTML(localizeAvatar(string(design.FaviconHTML())))
		},
		"relURL": relURL,
		"siteTitle": func() string {
			return siteTitle
		},
		"sitePages": func() []NavPage {
			return nil // overridden per generator
		},
		"formatDate": func(t time.Time) string {
			if t.IsZero() || t.Year() <= 1 {
				return ""
			}
			return t.UTC().Format("Jan 02, 2006")
		},
		"formatDateTime": func(t time.Time) string {
			if t.IsZero() || t.Year() <= 1 {
				return ""
			}
			return t.UTC().Format("2006-01-02 15:04:05 UTC")
		},
		"bookmarkDate": func(b linkding.Bookmark) time.Time {
			return b.Date()
		},
		"bookmarkURL": func(id int64) string {
			shard := id / 1000
			return relURL(fmt.Sprintf("b/%03d/%d/", shard, id))
		},
		// Intrinsic size of a cached preview, so the card can reserve the box
		// before the image loads. Unknown formats yield no attributes rather
		// than a wrong size.
		"imageDims": func(rawURL string) template.HTMLAttr {
			if assetDims == nil {
				return ""
			}
			w, h, ok := assetDims(rawURL)
			if !ok {
				return ""
			}
			return template.HTMLAttr(fmt.Sprintf(` width="%d" height="%d"`, w, h))
		},
		// A generated 320-pixel thumbnail when the build made one, else the
		// cached original. Cards render previews at a fraction of the stored
		// width, so the original wastes several times its bytes.
		"thumbURL": func(rawURL string) string {
			if assetThumb != nil {
				if rel, _, _, ok := assetThumb(rawURL); ok {
					return relURL(rel)
				}
			}
			return assetURL(rawURL)
		},
		"thumbDims": func(rawURL string) template.HTMLAttr {
			if assetThumb != nil {
				if _, w, h, ok := assetThumb(rawURL); ok {
					return template.HTMLAttr(fmt.Sprintf(` width="%d" height="%d"`, w, h))
				}
			}
			if assetDims == nil {
				return ""
			}
			w, h, ok := assetDims(rawURL)
			if !ok {
				return ""
			}
			return template.HTMLAttr(fmt.Sprintf(` width="%d" height="%d"`, w, h))
		},
		"assetURL": assetURL,
		"tagURL": func(tag string) string {
			safe := strings.ReplaceAll(tag, "/", "_")
			safe = strings.ReplaceAll(safe, "\\", "_")
			return relURL(fmt.Sprintf("tags/%s/", url.PathEscape(safe)))
		},
		"monthURL": func(year int, month time.Month) string {
			return relURL(fmt.Sprintf("archive/%04d/%02d/", year, int(month)))
		},
		"titleOrURL": func(b linkding.Bookmark) string {
			return b.DisplayTitle()
		},
		"snapshotURL": func(id int64) string {
			if snapshotPath == nil {
				return ""
			}
			rel := snapshotPath(id)
			if rel == "" {
				return ""
			}
			return relURL(rel)
		},
		"renderMarkdown": renderNotesMarkdown,
		// pageMeta renders the head tags a page's data describes: description,
		// canonical, Open Graph and Twitter. Every page passes URLPath,
		// MetaTitle, Description and OgType through its template data; without
		// siteURL the absolute tags are omitted rather than written wrong.
		"pageMeta": func(data any) template.HTML {
			m, _ := data.(map[string]any)
			str := func(key string) string {
				v, _ := m[key].(string)
				return v
			}
			noindex, _ := m["NoIndex"].(bool)

			title := str("MetaTitle")
			if title == "" {
				title = siteTitle
			}
			ogType := str("OgType")
			if ogType == "" {
				ogType = "website"
			}
			description := str("Description")

			var b strings.Builder
			esc := template.HTMLEscapeString
			if description != "" {
				fmt.Fprintf(&b, "<meta name=\"description\" content=\"%s\">\n", esc(description))
				fmt.Fprintf(&b, "<meta property=\"og:description\" content=\"%s\">\n", esc(description))
			}
			if noindex {
				b.WriteString("<meta name=\"robots\" content=\"noindex\">\n")
			} else if siteURL != "" {
				pageURL := strings.TrimRight(siteURL, "/") + relURL(str("URLPath"))
				fmt.Fprintf(&b, "<link rel=\"canonical\" href=\"%s\">\n", esc(pageURL))
				fmt.Fprintf(&b, "<meta property=\"og:url\" content=\"%s\">\n", esc(pageURL))
			}
			fmt.Fprintf(&b, "<meta property=\"og:type\" content=\"%s\">\n", esc(ogType))
			fmt.Fprintf(&b, "<meta property=\"og:site_name\" content=\"%s\">\n", esc(siteTitle))
			fmt.Fprintf(&b, "<meta property=\"og:title\" content=\"%s\">\n", esc(title))
			b.WriteString("<meta name=\"twitter:card\" content=\"summary\">\n")
			return template.HTML(b.String())
		},
	}
}

// LoadTemplates loads templates from overrideDir if provided/existing, or embedded FS.
// snapshotPath resolves a bookmark ID to the site-relative path of its downloaded
// archived snapshot, or "" when there is none; templates reach it as snapshotURL.
func LoadTemplates(overrideDir string, baseURL string, siteURL string, siteTitle string, pages []NavPage, snapshotPath func(int64) string, assetDims func(string) (int, int, bool), assetThumb func(string) (string, int, int, bool)) (*TemplateSet, error) {
	useDisk := false
	if overrideDir != "" {
		if stat, err := os.Stat(overrideDir); err == nil && stat.IsDir() {
			useDisk = true
		}
	}

	readTemplateFile := func(filename string) ([]byte, error) {
		if useDisk {
			diskPath := filepath.Join(overrideDir, filename)
			if content, err := os.ReadFile(diskPath); err == nil {
				return content, nil
			}
		}
		// Fall back to embedded FS
		return fs.ReadFile(EmbeddedFS, "html/"+filename)
	}

	parseOne := func(name string, files ...string) (*template.Template, error) {
		funcs := funcMap(baseURL, siteURL, siteTitle, snapshotPath, assetDims, assetThumb)
		funcs["sitePages"] = func() []NavPage {
			return pages
		}
		t := template.New(name).Funcs(funcs)
		for _, f := range files {
			content, err := readTemplateFile(f)
			if err != nil {
				return nil, fmt.Errorf("reading template %s: %w", f, err)
			}
			t, err = t.Parse(string(content))
			if err != nil {
				return nil, fmt.Errorf("parsing template %s: %w", f, err)
			}
		}
		return t, nil
	}
	indexTmpl, err := parseOne("index.html", "base.html", "bookmark_card.html", "index.html")
	if err != nil {
		return nil, err
	}

	archiveTmpl, err := parseOne("archive.html", "base.html", "archive.html")
	if err != nil {
		return nil, err
	}

	monthTmpl, err := parseOne("month.html", "base.html", "bookmark_card.html", "month.html")
	if err != nil {
		return nil, err
	}

	tagsTmpl, err := parseOne("tags.html", "base.html", "tags.html")
	if err != nil {
		return nil, err
	}

	tagDetailTmpl, err := parseOne("tag_detail.html", "base.html", "bookmark_card.html", "tag_detail.html")
	if err != nil {
		return nil, err
	}

	bookmarkTmpl, err := parseOne("bookmark.html", "base.html", "bookmark_card.html", "bookmark.html")
	if err != nil {
		return nil, err
	}

	searchTmpl, err := parseOne("search.html", "base.html", "search.html")
	if err != nil {
		return nil, err
	}

	pageTmpl, err := parseOne("page.html", "base.html", "page.html")
	if err != nil {
		return nil, err
	}

	notFoundTmpl, err := parseOne("404.html", "base.html", "bookmark_card.html", "404.html")
	if err != nil {
		return nil, err
	}

	return &TemplateSet{
		IndexTemplate:     indexTmpl,
		ArchiveTemplate:   archiveTmpl,
		MonthTemplate:     monthTmpl,
		TagsTemplate:      tagsTmpl,
		TagDetailTemplate: tagDetailTmpl,
		BookmarkTemplate:  bookmarkTmpl,
		SearchTemplate:    searchTmpl,
		PageTemplate:      pageTmpl,
		NotFoundTemplate:  notFoundTmpl,
	}, nil
}
