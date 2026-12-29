package ssg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// FingerprintFile records the inputs of the last complete build. It lives in
// the output directory so that deleting the output also forgets the build.
const FingerprintFile = ".linkding-ssg-build"

// Fingerprint hashes everything the generated site depends on: the bookmarks
// and SiteFingerprint.
func (g *Generator) Fingerprint(bookmarks []linkding.Bookmark, extra ...string) (string, error) {
	site, err := g.SiteFingerprint(extra...)
	if err != nil {
		return "", err
	}
	marked, err := json.Marshal(bookmarks)
	if err != nil {
		return "", fmt.Errorf("encoding bookmarks: %w", err)
	}
	h := sha256.New()
	writeField(h, "bookmarks", string(marked))
	writeField(h, "site", site)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SiteFingerprint hashes what shapes every page apart from the bookmarks: the
// options that shape the output, and the contents of the template, static and
// pages override directories. Callers add inputs the generator cannot see,
// such as the program itself and whether the site is indexed, as extra.
//
// Concurrency, the API token and the output directory are left out: none of
// them changes what is written.
func (g *Generator) SiteFingerprint(extra ...string) (string, error) {
	h := sha256.New()
	writeField(h, "base-url", g.opts.BaseURL)
	writeField(h, "site-url", g.opts.SiteURL)
	writeField(h, "recent-limit", fmt.Sprint(g.opts.RecentLimit))
	writeField(h, "rss-limit", fmt.Sprint(g.opts.RSSLimit))
	writeField(h, "site-title", g.opts.SiteTitle)
	writeField(h, "asset-dirs", strings.Join(g.opts.AssetDirs, ","))

	for _, dir := range []struct{ name, path string }{
		{"templates", g.opts.TemplatesDir},
		{"static", g.opts.StaticDir},
		{"pages", g.opts.PagesDir},
	} {
		writeField(h, dir.name+"-dir", dir.path)
		if err := hashDir(h, dir.path); err != nil {
			return "", fmt.Errorf("hashing %s directory: %w", dir.name, err)
		}
	}

	for _, e := range extra {
		writeField(h, "extra", e)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReadFingerprint returns the fingerprint of the last complete build into
// outputDir, or "" when there is none.
func ReadFingerprint(outputDir string) string {
	data, err := os.ReadFile(filepath.Join(outputDir, FingerprintFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// WriteFingerprint records a complete build into outputDir.
func WriteFingerprint(outputDir, fingerprint string) error {
	return os.WriteFile(filepath.Join(outputDir, FingerprintFile), []byte(fingerprint+"\n"), 0o644)
}

// ClearFingerprint forgets the last build, so an interrupted build is never
// mistaken for a complete one.
func ClearFingerprint(outputDir string) error {
	err := os.Remove(filepath.Join(outputDir, FingerprintFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// writeField length-prefixes each value so that adjacent fields cannot run
// together into the same bytes.
func writeField(h hash.Hash, name, value string) {
	fmt.Fprintf(h, "%s:%d:%s\n", name, len(value), value)
}

// hashDir adds every regular file under dir, by relative path and content.
// An empty path or a missing directory contributes nothing.
func hashDir(h hash.Hash, dir string) error {
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		content := sha256.New()
		if _, err := io.Copy(content, f); err != nil {
			return err
		}
		writeField(h, "file", filepath.ToSlash(rel)+"="+hex.EncodeToString(content.Sum(nil)))
		return nil
	})
}
