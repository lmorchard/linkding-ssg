package ssg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// SnapshotOptions configures downloading the archived snapshots linkding keeps
// for bookmarks (SingleFile HTML or PDF assets).
type SnapshotOptions struct {
	OutputDir   string
	Client      *linkding.Client
	Concurrency int
	// ProbeCache remembers previous "no snapshot" answers so a build does not
	// re-ask about the whole collection. Nil probes every bookmark.
	ProbeCache *ProbeCache
	// Recheck is how long a "no snapshot" answer is trusted. Zero disables the
	// cache's effect, so every bookmark is asked on every build.
	Recheck time.Duration
	// ProbeBudget caps how many bookmarks whose answer aged out are re-probed in
	// one run, oldest answer first, so a full sweep is spread across builds
	// instead of arriving as one spike. Zero probes every due bookmark.
	ProbeBudget int
	// Now is the clock; tests set it, production leaves it nil.
	Now func() time.Time
}

// snapshotExtensions are what the asset API can serve, in the order a cached
// snapshot is looked for.
var snapshotExtensions = []string{".html", ".pdf"}

// SnapshotDigest hashes a snapshot set. It joins the build fingerprint, so a
// snapshot appearing or disappearing rebuilds the pages that link to it: a
// snapshot can arrive for a bookmark older than the incremental build window,
// whose page would otherwise never be re-rendered.
func SnapshotDigest(snapshots map[int64]string) string {
	ids := make([]int64, 0, len(snapshots))
	for id := range snapshots {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	h := sha256.New()
	for _, id := range ids {
		fmt.Fprintf(h, "%d:%s\n", id, snapshots[id])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SnapshotRelPath returns the site-relative path of a bookmark's archived
// snapshot. Snapshots are sharded by bookmark ID, so a 35k-bookmark archive does
// not put every file in one directory.
func SnapshotRelPath(bookmarkID int64, ext string) string {
	return filepath.Join("static", "snapshots", fmt.Sprintf("%02x", bookmarkID&0xff), fmt.Sprintf("%d%s", bookmarkID, ext))
}

// cachedSnapshotPath returns the site-relative path of a snapshot already
// downloaded into outputDir, or "" when there is none.
func cachedSnapshotPath(outputDir string, bookmarkID int64) string {
	for _, ext := range snapshotExtensions {
		rel := SnapshotRelPath(bookmarkID, ext)
		if stat, err := os.Stat(filepath.Join(outputDir, rel)); err == nil && stat.Size() > 0 {
			return rel
		}
	}
	return ""
}

// SyncSnapshots downloads the archived snapshot of every bookmark that has one
// and returns each one's site-relative path keyed by bookmark ID. Snapshots
// already in the output directory are kept and not requested again; bookmarks
// without a completed snapshot are skipped. A download that fails is logged and
// left out of the result rather than failing the build.
func SyncSnapshots(ctx context.Context, bookmarks []linkding.Bookmark, opts SnapshotOptions) (map[int64]string, error) {
	local := make(map[int64]string, len(bookmarks))
	if opts.Client == nil {
		return local, nil
	}

	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}

	// Bookmarks that must be asked now are never deferred. Aged-out answers are
	// only rechecked up to the budget, oldest first, so the sweep is spread over
	// builds: all of a large collection's answers expire at the same moment.
	pending := make([]linkding.Bookmark, 0, len(bookmarks))
	type dueProbe struct {
		bookmark linkding.Bookmark
		since    time.Time
	}
	var due []dueProbe
	skipped := 0
	for _, b := range bookmarks {
		if rel := cachedSnapshotPath(opts.OutputDir, b.ID); rel != "" {
			local[b.ID] = rel
			continue
		}
		switch reason, since := opts.ProbeCache.Reason(b, now(), opts.Recheck); reason {
		case ProbeNow:
			pending = append(pending, b)
		case ProbeDue:
			due = append(due, dueProbe{bookmark: b, since: since})
		default:
			skipped++
		}
	}

	deferred := 0
	if len(due) > 0 {
		slices.SortFunc(due, func(a, b dueProbe) int { return a.since.Compare(b.since) })
		if opts.ProbeBudget > 0 && len(due) > opts.ProbeBudget {
			deferred = len(due) - opts.ProbeBudget
			due = due[:opts.ProbeBudget]
		}
		for _, d := range due {
			pending = append(pending, d.bookmark)
		}
	}
	cached := len(local)
	opts.ProbeCache.Prune(bookmarks)
	if len(pending) == 0 {
		if err := opts.ProbeCache.Save(); err != nil {
			log.Printf("Warning: %v", err)
		}
		if cached > 0 {
			log.Printf("All %d archived snapshots already cached in %s.", cached, filepath.Join(opts.OutputDir, "static", "snapshots"))
		}
		return local, nil
	}

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 16
	}
	if concurrency > len(pending) {
		concurrency = len(pending)
	}

	log.Printf("Checking %d bookmarks for archived snapshots (using %d workers, %d skipped by the probe cache, %d due answers deferred by the probe budget)...",
		len(pending), concurrency, skipped, deferred)

	ch := make(chan linkding.Bookmark, len(pending))
	for _, b := range pending {
		ch <- b
	}
	close(ch)

	var mu sync.Mutex
	var wg sync.WaitGroup
	var downloaded, absent, failed uint64

	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range ch {
				select {
				case <-ctx.Done():
					return
				default:
				}

				rel, found, err := downloadSnapshot(ctx, b.ID, opts)
				switch {
				case err != nil:
					// A failed probe is not an answer: ask again next build.
					atomic.AddUint64(&failed, 1)
					log.Printf("Warning: snapshot for bookmark %d: %v", b.ID, err)
					mu.Lock()
					opts.ProbeCache.Forget(b.ID)
					mu.Unlock()
				case !found:
					atomic.AddUint64(&absent, 1)
					mu.Lock()
					opts.ProbeCache.Record(b, false, now())
					mu.Unlock()
				default:
					atomic.AddUint64(&downloaded, 1)
					mu.Lock()
					opts.ProbeCache.Record(b, true, now())
					local[b.ID] = rel
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	if err := opts.ProbeCache.Save(); err != nil {
		log.Printf("Warning: %v", err)
	}

	log.Printf("Snapshot sync complete: %d downloaded, %d already cached, %d without a snapshot, %d skipped by the probe cache, %d deferred, %d failed.",
		downloaded, cached, absent, skipped, deferred, failed)
	return local, nil
}

// downloadSnapshot fetches the one completed snapshot asset of a bookmark. It
// reports whether there was one at all, so a bookmark without an archive is not
// counted as a failure.
func downloadSnapshot(ctx context.Context, bookmarkID int64, opts SnapshotOptions) (string, bool, error) {
	assets, err := opts.Client.ListBookmarkAssets(ctx, bookmarkID)
	if err != nil {
		return "", false, err
	}
	asset, ok := pickSnapshotAsset(assets)
	if !ok {
		return "", false, nil
	}

	rel := SnapshotRelPath(bookmarkID, snapshotExt(asset.ContentType))
	dest := filepath.Join(opts.OutputDir, rel)
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return "", false, err
	}

	tempFile, err := os.CreateTemp(filepath.Dir(dest), "snapshot-*.tmp")
	if err != nil {
		return "", false, err
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()

	if _, err := opts.Client.DownloadBookmarkAsset(ctx, bookmarkID, asset.ID, tempFile); err != nil {
		return "", false, err
	}
	if err := tempFile.Chmod(0644); err != nil {
		return "", false, err
	}
	if err := tempFile.Close(); err != nil {
		return "", false, err
	}
	if err := os.Rename(tempPath, dest); err != nil {
		return "", false, err
	}
	return rel, true, nil
}

// pickSnapshotAsset chooses the archived snapshot linkding reports as complete,
// preferring HTML over PDF so a browser opens the snapshot instead of a viewer.
func pickSnapshotAsset(assets []linkding.BookmarkAsset) (linkding.BookmarkAsset, bool) {
	pdf := -1
	for i, a := range assets {
		if a.AssetType != linkding.AssetTypeSnapshot || a.Status != linkding.AssetStatusComplete {
			continue
		}
		switch a.ContentType {
		case linkding.ContentTypeHTML:
			return a, true
		case linkding.ContentTypePDF:
			if pdf < 0 {
				pdf = i
			}
		}
	}
	if pdf >= 0 {
		return assets[pdf], true
	}
	return linkding.BookmarkAsset{}, false
}

func snapshotExt(contentType string) string {
	if contentType == linkding.ContentTypePDF {
		return ".pdf"
	}
	return ".html"
}
