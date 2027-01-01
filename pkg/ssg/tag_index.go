package ssg

import (
	"fmt"
	"sort"
	"strings"
)

// tagIndexPageSize is how many tags one page of the tag directory lists. The
// directory grows with the vocabulary, not the collection — a synced library
// carried 9,241 tags in one flat list, 1.1 MB of HTML.
const tagIndexPageSize = 1000

// tagIndexPageCount is how many pages a directory of count tags needs, at least
// one so an empty directory still has a page.
func tagIndexPageCount(count int) int {
	if count <= 0 {
		return 1
	}
	return (count + tagIndexPageSize - 1) / tagIndexPageSize
}

// tagIndexPath is the site-relative path of one page of the directory: tags/
// for the first, tags-index/page/<n>/ after it. The later pages live outside
// tags/ because every name directly under tags/ belongs to a tag — the live
// vocabulary already contains a tag named "all", so a subdirectory such as
// tags/all/ or tags/page/ cannot be claimed.
func tagIndexPath(page int) string {
	if page <= 1 {
		return "tags/"
	}
	return fmt.Sprintf("tags-index/page/%d/", page)
}

// tagLetter is the section a tag belongs to in the directory: A–Z by first
// rune, "0-9" for a leading digit, "#" for anything else.
func tagLetter(name string) string {
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z':
			return strings.ToUpper(string(r))
		case r >= '0' && r <= '9':
			return "0-9"
		default:
			return "#"
		}
	}
	return "#"
}

// tagLetterAnchor is the in-page id of a section, stable across pages.
func tagLetterAnchor(letter string) string {
	switch letter {
	case "0-9":
		return "letter-digits"
	case "#":
		return "letter-other"
	}
	return "letter-" + strings.ToLower(letter)
}

// TagGroup is one letter's run of tags on a page of the directory.
type TagGroup struct {
	Letter string
	Anchor string
	Tags   []*TagBucket
}

// TagLetterLink is one entry of the directory's letter legend.
type TagLetterLink struct {
	Letter string
	Anchor string
	Path   string
	Count  int
}

// tagLetterRank orders sections: A–Z, then digits, then everything else.
func tagLetterRank(letter string) int {
	switch letter {
	case "0-9":
		return 26
	case "#":
		return 27
	}
	return int(letter[0] - 'A')
}

// sortTagsForDirectory returns the tags in directory order: by section, then
// alphabetically. ArchiveIndex sorts tags by bookmark count for its own use,
// which interleaves letters and would fragment every section.
func sortTagsForDirectory(tags []*TagBucket) []*TagBucket {
	sorted := make([]*TagBucket, len(tags))
	copy(sorted, tags)
	sort.SliceStable(sorted, func(i, j int) bool {
		li, lj := tagLetter(sorted[i].Name), tagLetter(sorted[j].Name)
		if ri, rj := tagLetterRank(li), tagLetterRank(lj); ri != rj {
			return ri < rj
		}
		return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
	})
	return sorted
}

// groupTagsByLetter splits one page's tags into consecutive letter runs.
func groupTagsByLetter(tags []*TagBucket) []TagGroup {
	var groups []TagGroup
	for _, t := range tags {
		letter := tagLetter(t.Name)
		if n := len(groups); n > 0 && groups[n-1].Letter == letter {
			groups[n-1].Tags = append(groups[n-1].Tags, t)
			continue
		}
		groups = append(groups, TagGroup{Letter: letter, Anchor: tagLetterAnchor(letter), Tags: []*TagBucket{t}})
	}
	return groups
}

// buildTagLetterLinks maps every letter present in the whole directory to the
// page and anchor where it starts.
func buildTagLetterLinks(tags []*TagBucket) []TagLetterLink {
	var links []TagLetterLink
	for i, t := range tags {
		letter := tagLetter(t.Name)
		if n := len(links); n > 0 && links[n-1].Letter == letter {
			links[n-1].Count++
			continue
		}
		links = append(links, TagLetterLink{
			Letter: letter,
			Anchor: tagLetterAnchor(letter),
			Path:   tagIndexPath(i/tagIndexPageSize + 1),
			Count:  1,
		})
	}
	return links
}
