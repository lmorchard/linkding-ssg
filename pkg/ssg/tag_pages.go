package ssg

import "fmt"

// tagPageSize is how many bookmarks one tag page lists. Linkding tags are
// unbounded — a synced library often carries one tag on tens of thousands of
// bookmarks — and an unpaginated page for such a tag ran to 14 MB of HTML.
const tagPageSize = 200

// tagPageCount is how many pages a tag with count bookmarks needs, at least one
// so an empty tag still has a page.
func tagPageCount(count int) int {
	if count <= 0 {
		return 1
	}
	return (count + tagPageSize - 1) / tagPageSize
}

// tagPagePath is the site-relative path of one page of a tag: the tag's own page
// for the first, tags/<slug>/page/<n>/ after it.
func tagPagePath(slug string, page int) string {
	if page <= 1 {
		return fmt.Sprintf("tags/%s/", slug)
	}
	return fmt.Sprintf("tags/%s/page/%d/", slug, page)
}
