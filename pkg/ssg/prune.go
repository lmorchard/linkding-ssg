package ssg

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// pruneStale removes the page directories a build did not render: permalinks of
// bookmarks that are no longer in the snapshot, tag pages no bookmark uses, and
// month pages that no longer hold a bookmark. Only the three trees the generator
// owns are touched, so static assets, the search bundles and custom pages stay.
// Call it only from a build that covers every page.
func (g *Generator) pruneStale(sel Selection) (int, error) {
	pruned := 0

	keepPermalinks := make(map[string]bool, len(sel.Bookmarks))
	for _, b := range sel.Bookmarks {
		keepPermalinks[filepath.Dir(ShardedIDFilePath(b.ID))] = true
	}
	shards, err := subdirectories(filepath.Join(g.opts.OutputDir, "b"))
	if err != nil {
		return 0, err
	}
	for _, shard := range shards {
		shardRel := filepath.Join("b", shard)
		ids, err := subdirectories(filepath.Join(g.opts.OutputDir, shardRel))
		if err != nil {
			return 0, err
		}
		for _, id := range ids {
			rel := filepath.Join(shardRel, id)
			if keepPermalinks[rel] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(g.opts.OutputDir, rel)); err != nil {
				return pruned, fmt.Errorf("removing %s: %w", rel, err)
			}
			pruned++
		}
		removeIfEmpty(filepath.Join(g.opts.OutputDir, shardRel))
	}

	keepTags := make(map[string]bool, len(sel.Tags))
	for _, t := range sel.Tags {
		keepTags[filepath.Join("tags", SafeTagSlug(t.Name))] = true
	}
	keepTagPages := make(map[string]int, len(sel.Tags))
	for _, t := range sel.Tags {
		keepTagPages[SafeTagSlug(t.Name)] = tagPageCount(len(t.Bookmarks))
	}
	slugs, err := subdirectories(filepath.Join(g.opts.OutputDir, "tags"))
	if err != nil {
		return pruned, err
	}
	for _, slug := range slugs {
		rel := filepath.Join("tags", slug)
		if keepTags[rel] {
			// A tag that shrank leaves later pages behind; the first page and the
			// feed live in the tag's own directory and stay.
			pageDirs, err := subdirectories(filepath.Join(g.opts.OutputDir, rel, "page"))
			if err != nil {
				return pruned, err
			}
			for _, dir := range pageDirs {
				n, err := strconv.Atoi(dir)
				if err == nil && n >= 2 && n <= keepTagPages[slug] {
					continue
				}
				pageRel := filepath.Join(rel, "page", dir)
				if err := os.RemoveAll(filepath.Join(g.opts.OutputDir, pageRel)); err != nil {
					return pruned, fmt.Errorf("removing %s: %w", pageRel, err)
				}
				pruned++
			}
			removeIfEmpty(filepath.Join(g.opts.OutputDir, rel, "page"))
			continue
		}
		if err := os.RemoveAll(filepath.Join(g.opts.OutputDir, rel)); err != nil {
			return pruned, fmt.Errorf("removing %s: %w", rel, err)
		}
		pruned++
	}

	// The tag directory paginates outside tags/ so no tag name can claim it;
	// a shrinking vocabulary leaves later pages behind.
	indexPages := tagIndexPageCount(len(sel.Tags))
	indexPageDirs, err := subdirectories(filepath.Join(g.opts.OutputDir, "tags-index", "page"))
	if err != nil {
		return pruned, err
	}
	for _, dir := range indexPageDirs {
		n, err := strconv.Atoi(dir)
		if err == nil && n >= 2 && n <= indexPages {
			continue
		}
		rel := filepath.Join("tags-index", "page", dir)
		if err := os.RemoveAll(filepath.Join(g.opts.OutputDir, rel)); err != nil {
			return pruned, fmt.Errorf("removing %s: %w", rel, err)
		}
		pruned++
	}
	removeIfEmpty(filepath.Join(g.opts.OutputDir, "tags-index", "page"))
	removeIfEmpty(filepath.Join(g.opts.OutputDir, "tags-index"))

	keepMonths := make(map[string]bool, len(sel.Months))
	for _, m := range sel.Months {
		keepMonths[filepath.Join("archive", fmt.Sprintf("%04d", m.Year), fmt.Sprintf("%02d", int(m.Month)))] = true
	}
	years, err := subdirectories(filepath.Join(g.opts.OutputDir, "archive"))
	if err != nil {
		return pruned, err
	}
	for _, year := range years {
		yearRel := filepath.Join("archive", year)
		months, err := subdirectories(filepath.Join(g.opts.OutputDir, yearRel))
		if err != nil {
			return pruned, err
		}
		for _, month := range months {
			rel := filepath.Join(yearRel, month)
			if keepMonths[rel] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(g.opts.OutputDir, rel)); err != nil {
				return pruned, fmt.Errorf("removing %s: %w", rel, err)
			}
			pruned++
		}
		removeIfEmpty(filepath.Join(g.opts.OutputDir, yearRel))
	}

	return pruned, nil
}

// subdirectories lists the names of dir's subdirectories, treating a missing dir
// as empty.
func subdirectories(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// removeIfEmpty deletes dir when nothing is left inside it, and does nothing
// otherwise.
func removeIfEmpty(dir string) {
	_ = os.Remove(dir)
}
