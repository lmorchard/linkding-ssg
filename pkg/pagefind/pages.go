package pagefind

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

// PagesOptions configures IndexPages.
type PagesOptions struct {
	SiteDir      string
	Pages        []string // slash-separated paths under SiteDir
	Bundle       string   // directory under SiteDir that receives the index, e.g. "pagefind"
	PagefindPath string   // optional explicit path to pagefind binary
	CacheDir     string   // optional directory to extract embedded binary (default: data/bin)
}

// IndexPages indexes only Pages into SiteDir/Bundle. It hard-links them into
// a staging tree that mirrors their paths, so result URLs match the site, and
// builds into a fresh directory that replaces the bundle once complete:
// pagefind never removes files from its output directory, so building in
// place would keep fragments of pages since dropped.
func IndexPages(ctx context.Context, opts PagesOptions) error {
	if len(opts.Pages) == 0 {
		return fmt.Errorf("no pages to index into %s", opts.Bundle)
	}
	binPath, err := resolvePagefindBinary(IndexOptions{PagefindPath: opts.PagefindPath, CacheDir: opts.CacheDir})
	if err != nil {
		return err
	}
	site, err := filepath.Abs(opts.SiteDir)
	if err != nil {
		return err
	}
	stage := filepath.Join(site, ".pagefind-src", opts.Bundle)
	out := filepath.Join(site, ".pagefind-out", opts.Bundle)
	old := out + ".old"
	defer removeScratch(stage, out, old)
	for _, dir := range []string{stage, out, old} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}

	for _, p := range opts.Pages {
		rel := filepath.FromSlash(p)
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Link(filepath.Join(site, rel), dst); err != nil {
			return fmt.Errorf("staging %s for pagefind: %w", p, err)
		}
	}

	cmd := exec.CommandContext(ctx, binPath, "--site", stage, "--output-path", out)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pagefind execution failed (%s): %w", binPath, err)
	}

	final := filepath.Join(site, opts.Bundle)
	if err := os.Rename(final, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(out, final)
}

// removeScratch deletes the given trees, then their parent directories once
// no other bundle's scratch is in them.
func removeScratch(dirs ...string) {
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	for _, d := range dirs {
		_ = os.Remove(filepath.Dir(d)) // fails, harmlessly, while not empty
	}
}
