package ssg

import (
	"slices"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

func scopeDay(y int, m time.Month) time.Time {
	return time.Date(y, m, 10, 12, 0, 0, 0, time.UTC)
}

// scopeFixture spans four months: January, March, May and July 2025. The
// only bookmark tagged "new" spells it " new ", so selecting "new" proves the
// names are trimmed.
func scopeFixture() *ArchiveIndex {
	return BuildIndex([]linkding.Bookmark{
		{ID: 1, Title: "jan", TagNames: []string{"old"}, DateCreated: scopeDay(2025, time.January)},
		{ID: 2, Title: "mar", TagNames: []string{"old", "shared"}, DateCreated: scopeDay(2025, time.March)},
		{ID: 3, Title: "may", TagNames: []string{"mid"}, DateCreated: scopeDay(2025, time.May)},
		{ID: 4, Title: "jul", TagNames: []string{"shared", " new "}, DateCreated: scopeDay(2025, time.July)},
		{ID: 5, Title: "jul2", TagNames: []string{"later"}, DateCreated: scopeDay(2025, time.July).Add(time.Hour)},
	}, 10)
}

func bookmarkIDs(bs []linkding.Bookmark) []int64 {
	var out []int64
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func monthKeys(ms []*MonthBucket) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Key)
	}
	return out
}

func tagNames(ts []*TagBucket) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestScope_SelectsRecentPagesByDate(t *testing.T) {
	idx := scopeFixture()
	sel := Scope{Boundary: time.Date(2025, time.June, 1, 0, 0, 0, 0, time.UTC)}.Select(idx)

	if got, want := bookmarkIDs(sel.Bookmarks), []int64{5, 4}; !slices.Equal(got, want) {
		t.Errorf("bookmarks = %v, want %v", got, want)
	}
	// July holds the recent bookmarks; May is its Prev, whose Next link points at July.
	if got, want := monthKeys(sel.Months), []string{"2025-07", "2025-05"}; !slices.Equal(got, want) {
		t.Errorf("months = %v, want %v", got, want)
	}
	var wantTags []string
	for _, tag := range idx.Tags {
		if tag.Name == "new" || tag.Name == "shared" || tag.Name == "later" {
			wantTags = append(wantTags, tag.Name)
		}
	}
	if got := tagNames(sel.Tags); !slices.Equal(got, wantTags) {
		t.Errorf("tags = %v, want %v (index order)", got, wantTags)
	}
}

func TestScope_SelectsBothNeighbours(t *testing.T) {
	sel := Scope{Boundary: time.Date(2025, time.March, 1, 0, 0, 0, 0, time.UTC)}.Select(scopeFixture())

	// March, May and July are recent; January is March's Prev. May is both
	// recent and July's Prev, and appears once.
	if got, want := monthKeys(sel.Months), []string{"2025-07", "2025-05", "2025-03", "2025-01"}; !slices.Equal(got, want) {
		t.Errorf("months = %v, want %v", got, want)
	}
}

func TestScope_ZeroSelectsEverything(t *testing.T) {
	idx := scopeFixture()
	sel := Scope{}.Select(idx)

	if got, want := bookmarkIDs(sel.Bookmarks), bookmarkIDs(idx.AllBookmarks); !slices.Equal(got, want) {
		t.Errorf("bookmarks = %v, want %v", got, want)
	}
	if got, want := monthKeys(sel.Months), monthKeys(idx.Months); !slices.Equal(got, want) {
		t.Errorf("months = %v, want %v", got, want)
	}
	if got, want := tagNames(sel.Tags), tagNames(idx.Tags); !slices.Equal(got, want) {
		t.Errorf("tags = %v, want %v", got, want)
	}
}

func TestScope_TagNamesAreTrimmed(t *testing.T) {
	sel := Scope{Boundary: time.Date(2025, time.July, 1, 0, 0, 0, 0, time.UTC)}.Select(scopeFixture())

	names := tagNames(sel.Tags)
	if n := len(slices.DeleteFunc(slices.Clone(names), func(s string) bool { return s != "new" })); n != 1 {
		t.Errorf("tag %q selected %d times in %v, want once", "new", n, names)
	}
	if slices.Contains(names, " new ") {
		t.Errorf("untrimmed tag name selected: %v", names)
	}
}
