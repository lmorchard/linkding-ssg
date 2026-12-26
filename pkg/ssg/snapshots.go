package ssg

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// SnapshotOptions configures downloading the archived snapshots linkding keeps
// for bookmarks (SingleFile HTML or PDF assets).
type SnapshotOptions struct {
	OutputDir   string
	Client      *linkding.Client
	Concurrency int
}

// snapshotExtensions are what the asset API can serve, in the order a cached
// snapshot is looked for.
var snapshotExtensions = []string{".html", ".pdf"}

// downloadSnapshots fills g.snapshots for the selected bookmarks, warning rather
// than failing the build when the API or token is unusable.
func (g *Generator) downloadSnapshots(bookmarks []linkding.Bookmark) {
	if g.opts.ApiToken == "" {
		log.Println("Warning: skipping archived snapshots: no API token (--token or LINKDING_TOKEN).")
		return
	}
	client, err := linkding.NewClient(linkding.ClientOptions{BaseURL: g.opts.ApiURL, Token: g.opts.ApiToken})
	if err != nil {
		log.Printf("Warning: skipping archived snapshots: %v", err)
		return
	}
	snaps, err := SyncSnapshots(context.Background(), bookmarks, SnapshotOptions{
		OutputDir:   g.opts.OutputDir,
		Client:      client,
		Concurrency: g.opts.Concurrency,
	})
	if err != nil {
		log.Printf("Warning: snapshot sync encountered errors: %v", err)
	}
	g.snapshots = snaps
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

	pending := make([]linkding.Bookmark, 0, len(bookmarks))
	for _, b := range bookmarks {
		if rel := cachedSnapshotPath(opts.OutputDir, b.ID); rel != "" {
			local[b.ID] = rel
		} else {
			pending = append(pending, b)
		}
	}
	cached := len(local)
	if len(pending) == 0 {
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

	log.Printf("Checking %d bookmarks for archived snapshots (using %d workers)...", len(pending), concurrency)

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

				rel, downloadedNow, err := downloadSnapshot(ctx, b.ID, opts)
				switch {
				case err != nil:
					atomic.AddUint64(&failed, 1)
					log.Printf("Warning: snapshot for bookmark %d: %v", b.ID, err)
				case !downloadedNow:
					atomic.AddUint64(&absent, 1)
				default:
					atomic.AddUint64(&downloaded, 1)
					mu.Lock()
					local[b.ID] = rel
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	log.Printf("Snapshot sync complete: %d downloaded, %d already cached, %d without a snapshot, %d failed.",
		downloaded, cached, absent, failed)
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
