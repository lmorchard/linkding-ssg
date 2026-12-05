package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/pkg/ssg"
)

type buildKind string

const (
	buildSingle      buildKind = "single"      // --history-days 0: every page, one search index
	buildFull        buildKind = "full"        // every page; moves the boundary
	buildIncremental buildKind = "incremental" // only pages that can show a recent bookmark
)

type buildPlan struct {
	Kind   buildKind
	Render ssg.Scope // what Generate renders; the zero Scope renders everything
	Split  ssg.Scope // where recent bookmarks end and history begins
	MaxID  int64     // the highest bookmark ID, which a full build records
	Reason string

	// HistoryPages counts the bookmarks in the history search index: the
	// ones a full build puts there, or what the last full build recorded.
	HistoryPages int
}

// decideBuild picks the kind of build. A full build sets the boundary to
// now − days, or to the newest bookmark's date if none is that recent, so the
// recent side is never empty: pagefind refuses to build an empty index.
func decideBuild(now time.Time, days int, forceFull bool, site string, last ssg.History, haveLast bool, bookmarks []linkding.Bookmark) buildPlan {
	if days == 0 {
		return buildPlan{Kind: buildSingle, Reason: "--history-days 0"}
	}

	var reason string
	switch {
	case forceFull:
		reason = "--full-build"
	case !haveLast:
		reason = "no history boundary recorded"
	case last.Days != days:
		reason = fmt.Sprintf("--history-days changed from %d to %d", last.Days, days)
	case last.Site != site:
		reason = "templates, options or program changed"
	case slices.ContainsFunc(bookmarks, func(b linkding.Bookmark) bool {
		return b.ID > last.MaxID && !last.Scope().IsRecent(b)
	}):
		reason = "a new bookmark is dated before the boundary"
	case !slices.ContainsFunc(bookmarks, last.Scope().IsRecent):
		reason = "no bookmark is recent under the recorded boundary"
	}
	if reason == "" {
		return buildPlan{
			Kind:   buildIncremental,
			Render: last.Scope(),
			Split:  last.Scope(),
			MaxID:  last.MaxID,
			Reason: "boundary recorded " + last.Boundary.Format(time.RFC3339),

			HistoryPages: last.HistoryPages,
		}
	}

	boundary := now.UTC().Add(-time.Duration(days) * 24 * time.Hour).Truncate(time.Second)
	var maxID int64
	var newest time.Time
	for _, b := range bookmarks {
		maxID = max(maxID, b.ID)
		if b.Date().After(newest) {
			newest = b.Date()
		}
	}
	if !newest.IsZero() && newest.Before(boundary) {
		boundary = newest.UTC()
	}
	split := ssg.Scope{Boundary: boundary}
	history := 0
	for _, b := range bookmarks {
		if !split.IsRecent(b) {
			history++
		}
	}
	return buildPlan{Kind: buildFull, Split: split, MaxID: maxID, Reason: reason, HistoryPages: history}
}
