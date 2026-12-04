package ssg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

type RSSFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel RSSChannel `xml:"channel"`
}

type RSSChannel struct {
	Title         string    `xml:"title"`
	Link          string    `xml:"link"`
	Description   string    `xml:"description"`
	LastBuildDate string    `xml:"lastBuildDate,omitempty"`
	Items         []RSSItem `xml:"item"`
}

type RSSItem struct {
	Title       string        `xml:"title"`
	Link        string        `xml:"link"`
	Description string        `xml:"description"`
	PubDate     string        `xml:"pubDate"`
	GUID        RSSGUID       `xml:"guid"`
	Categories  []string      `xml:"category,omitempty"`
	Enclosure   *RSSEnclosure `xml:"enclosure,omitempty"`
}

type RSSGUID struct {
	Value       string `xml:",chardata"`
	IsPermaLink bool   `xml:"isPermaLink,attr"`
}

type RSSEnclosure struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

// GenerateRSS writes an RSS 2.0 file for bookmarks, leaving the file alone
// when it already holds the same feed.
func GenerateRSS(filePath, title, siteLink, description string, bookmarks []linkding.Bookmark, limit int) error {
	content, err := RenderRSS(title, siteLink, description, bookmarks, limit)
	if err != nil {
		return err
	}
	_, err = writeIfChanged(filePath, content)
	return err
}

// RenderRSS renders an RSS 2.0 feed of the first limit bookmarks.
//
// lastBuildDate is the newest item's date rather than the time of the build,
// so the same bookmarks always render the same bytes and an unchanged feed is
// not rewritten (or re-fetched by readers) on every run.
func RenderRSS(title, siteLink, description string, bookmarks []linkding.Bookmark, limit int) ([]byte, error) {
	if limit <= 0 {
		limit = 15
	}
	if len(bookmarks) > limit {
		bookmarks = bookmarks[:limit]
	}

	var items []RSSItem
	var newest time.Time
	for _, b := range bookmarks {
		descParts := []string{}
		if desc := b.DisplayDescription(); desc != "" {
			descParts = append(descParts, desc)
		}
		if b.Notes != "" {
			descParts = append(descParts, "<p><strong>Notes:</strong> "+b.Notes+"</p>")
		}
		if len(b.TagNames) > 0 {
			descParts = append(descParts, "<p><strong>Tags:</strong> #"+strings.Join(b.TagNames, " #")+"</p>")
		}

		itemDate := b.Date()
		pubDate := ""
		if !itemDate.IsZero() && itemDate.Year() > 1 {
			pubDate = itemDate.UTC().Format(time.RFC1123Z)
			if itemDate.After(newest) {
				newest = itemDate
			}
		}

		item := RSSItem{
			Title:       b.DisplayTitle(),
			Link:        b.URL,
			Description: strings.Join(descParts, "<br/>\n"),
			PubDate:     pubDate,
			GUID: RSSGUID{
				Value:       fmt.Sprintf("linkding-ssg:bookmark:%d", b.ID),
				IsPermaLink: false,
			},
			Categories: b.TagNames,
		}

		if b.PreviewImageURL != "" {
			mediaType := "image/jpeg"
			lower := strings.ToLower(b.PreviewImageURL)
			if strings.HasSuffix(lower, ".png") {
				mediaType = "image/png"
			} else if strings.HasSuffix(lower, ".webp") {
				mediaType = "image/webp"
			}
			item.Enclosure = &RSSEnclosure{
				URL:  b.PreviewImageURL,
				Type: mediaType,
			}
		}

		items = append(items, item)
	}

	lastBuildDate := ""
	if !newest.IsZero() {
		lastBuildDate = newest.UTC().Format(time.RFC1123Z)
	}
	feed := RSSFeed{
		Version: "2.0",
		Channel: RSSChannel{
			Title:         title,
			Link:          siteLink,
			Description:   description,
			LastBuildDate: lastBuildDate,
			Items:         items,
		},
	}

	var buf bytes.Buffer
	buf.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	encoder := xml.NewEncoder(&buf)
	encoder.Indent("", "  ")
	if err := encoder.Encode(feed); err != nil {
		return nil, fmt.Errorf("encoding RSS XML: %w", err)
	}
	buf.WriteString("\n")
	return buf.Bytes(), nil
}

// FullURL resolves a relative path against baseURL.
func FullURL(baseURL, relPath string) string {
	relPath = strings.TrimLeft(relPath, "/")
	if baseURL == "" {
		return "/" + relPath
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return strings.TrimRight(baseURL, "/") + "/" + relPath
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + relPath
	return u.String()
}
