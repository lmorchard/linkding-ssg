package ssg

import (
	"slices"
	"strings"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// Scope divides bookmarks into recent ones, dated on or after Boundary, and
// history. The zero Scope counts every bookmark as recent.
type Scope struct {
	Boundary time.Time
}

// IsRecent reports whether b falls on the recent side of the boundary.
func (s Scope) IsRecent(b linkding.Bookmark) bool {
	return !b.Date().Before(s.Boundary)
}

// Selection is what one build renders.
type Selection struct {
	Bookmarks []linkding.Bookmark
	Months    []*MonthBucket
	Tags      []*TagBucket
}

// Select picks the pages of idx that can show a recent bookmark: its
// permalink, its tags, its month, and that month's neighbours, whose
// Prev/Next links change when the month is new. Each list keeps idx's order.
func (s Scope) Select(idx *ArchiveIndex) Selection {
	var sel Selection
	tags := make(map[string]bool)
	for _, b := range idx.AllBookmarks {
		if !s.IsRecent(b) {
			continue
		}
		sel.Bookmarks = append(sel.Bookmarks, b)
		for _, t := range b.TagNames {
			tags[strings.TrimSpace(t)] = true
		}
	}

	months := make(map[*MonthBucket]bool)
	for _, m := range idx.Months {
		if !slices.ContainsFunc(m.Bookmarks, s.IsRecent) {
			continue
		}
		months[m] = true
		if m.Prev != nil {
			months[m.Prev] = true
		}
		if m.Next != nil {
			months[m.Next] = true
		}
	}
	for _, m := range idx.Months {
		if months[m] {
			sel.Months = append(sel.Months, m)
		}
	}

	for _, t := range idx.Tags {
		if tags[t.Name] {
			sel.Tags = append(sel.Tags, t)
		}
	}
	return sel
}
