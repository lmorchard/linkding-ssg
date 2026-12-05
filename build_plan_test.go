package main

import (
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/pkg/ssg"
)

func TestDecideBuild(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	daysAgo := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	old := linkding.Bookmark{ID: 1, DateCreated: daysAgo(400)}
	recent := linkding.Bookmark{ID: 2, DateCreated: daysAgo(2)}
	both := []linkding.Bookmark{old, recent}
	last := ssg.History{Boundary: daysAgo(30), MaxID: 2, Days: 30, Site: "s", HistoryPages: 1}

	tests := []struct {
		name       string
		days       int
		forceFull  bool
		last       ssg.History
		haveLast   bool
		bookmarks  []linkding.Bookmark
		wantKind   buildKind
		wantReason string
		wantSplit  time.Time
	}{
		{name: "history days 0", days: 0, last: last, haveLast: true, bookmarks: both, wantKind: buildSingle},
		{name: "forced", days: 30, forceFull: true, last: last, haveLast: true, bookmarks: both,
			wantKind: buildFull, wantReason: "--full-build", wantSplit: daysAgo(30)},
		{name: "no history", days: 30, bookmarks: both,
			wantKind: buildFull, wantReason: "no history", wantSplit: daysAgo(30)},
		{name: "days changed", days: 30, last: ssg.History{Boundary: daysAgo(60), MaxID: 2, Days: 60, Site: "s"}, haveLast: true, bookmarks: both,
			wantKind: buildFull, wantReason: "changed from 60 to 30", wantSplit: daysAgo(30)},
		{name: "site changed", days: 30, last: ssg.History{Boundary: daysAgo(30), MaxID: 2, Days: 30, Site: "other"}, haveLast: true, bookmarks: both,
			wantKind: buildFull, wantReason: "changed", wantSplit: daysAgo(30)},
		{name: "matching history", days: 30, last: last, haveLast: true, bookmarks: both,
			wantKind: buildIncremental, wantSplit: daysAgo(30)},
		{name: "nothing recent left", days: 30, last: last, haveLast: true, bookmarks: []linkding.Bookmark{old},
			wantKind: buildFull, wantReason: "no bookmark is recent", wantSplit: daysAgo(400)},
		{name: "new bookmark dated before the boundary", days: 30, last: last, haveLast: true,
			bookmarks: []linkding.Bookmark{old, recent, {ID: 3, DateCreated: daysAgo(100)}},
			wantKind:  buildFull, wantReason: "dated before the boundary", wantSplit: daysAgo(30)},
		{name: "new recent bookmark", days: 30, last: last, haveLast: true,
			bookmarks: []linkding.Bookmark{old, recent, {ID: 3, DateCreated: now}},
			wantKind:  buildIncremental, wantSplit: daysAgo(30)},
		{name: "no history, newest bookmark older than the window", days: 30,
			bookmarks: []linkding.Bookmark{old, {ID: 2, DateCreated: daysAgo(90)}},
			wantKind:  buildFull, wantSplit: daysAgo(90)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := decideBuild(now, tt.days, tt.forceFull, "s", tt.last, tt.haveLast, tt.bookmarks)
			if plan.Kind != tt.wantKind {
				t.Fatalf("kind = %s (%s), want %s", plan.Kind, plan.Reason, tt.wantKind)
			}
			if !strings.Contains(plan.Reason, tt.wantReason) {
				t.Errorf("reason = %q, want it to mention %q", plan.Reason, tt.wantReason)
			}
			if !plan.Split.Boundary.Equal(tt.wantSplit) {
				t.Errorf("split boundary = %s, want %s", plan.Split.Boundary, tt.wantSplit)
			}
			switch plan.Kind {
			case buildIncremental:
				if plan.Render != tt.last.Scope() || plan.MaxID != tt.last.MaxID || plan.HistoryPages != tt.last.HistoryPages {
					t.Errorf("incremental plan %+v does not reuse the recorded history %+v", plan, tt.last)
				}
			case buildFull:
				if plan.Render != (ssg.Scope{}) {
					t.Errorf("full build renders %+v, want everything", plan.Render)
				}
				var maxID int64
				for _, b := range tt.bookmarks {
					maxID = max(maxID, b.ID)
				}
				if plan.MaxID != maxID {
					t.Errorf("MaxID = %d, want %d", plan.MaxID, maxID)
				}
				history := 0
				for _, b := range tt.bookmarks {
					if !plan.Split.IsRecent(b) {
						history++
					}
				}
				if plan.HistoryPages != history {
					t.Errorf("HistoryPages = %d, want %d", plan.HistoryPages, history)
				}
			case buildSingle:
				if plan.HistoryPages != 0 {
					t.Errorf("a single-index build has %d history pages", plan.HistoryPages)
				}
			}
		})
	}
}
