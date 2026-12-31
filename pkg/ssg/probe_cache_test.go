package ssg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// probeBookmarks returns bookmarks old enough that the freshness rule does not
// apply, so only the cache decides whether they are probed.
func probeBookmarks(now time.Time) []linkding.Bookmark {
	old := now.Add(-30 * 24 * time.Hour)
	return []linkding.Bookmark{
		{ID: 1, DateAdded: old, DateModified: old},
		{ID: 2, DateAdded: old, DateModified: old},
	}
}

func newProbeCache(t *testing.T, path string) *ProbeCache {
	t.Helper()
	cache, err := LoadProbeCache(path)
	if err != nil {
		t.Fatalf("LoadProbeCache: %v", err)
	}
	return cache
}

// TestSyncSnapshots_ProbeCacheSkipsRepeatedProbes covers the cost this cache
// exists to remove: a second build must not ask about bookmarks whose answer it
// already knows.
func TestSyncSnapshots_ProbeCacheSkipsRepeatedProbes(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	bookmarks := probeBookmarks(now)

	opts := SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 2 {
		t.Fatalf("first run listed %d bookmarks, want 2", got)
	}

	// A fresh cache object, as the next process would build it.
	opts.ProbeCache = newProbeCache(t, cachePath)
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("second SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 2 {
		t.Errorf("second run probed again: %d total asset-list requests, want 2", got)
	}
}

// TestSyncSnapshots_ProbeCacheReasksForNewBookmarks covers the freshness rule:
// a bookmark added recently may be archived minutes after it was saved, and
// archiving does not touch its date_modified, so the cached "no snapshot"
// answer must not hide it.
func TestSyncSnapshots_ProbeCacheReasksForNewBookmarks(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	fresh := []linkding.Bookmark{{ID: 7, DateAdded: now.Add(-time.Hour), DateModified: now.Add(-time.Hour)}}

	opts := SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	if _, err := SyncSnapshots(context.Background(), fresh, opts); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 1 {
		t.Fatalf("first run listed %d bookmarks, want 1", got)
	}

	// Linkding archives the bookmark; date_modified is unchanged.
	api.assets[7] = []linkding.BookmarkAsset{{
		ID: 70, AssetType: linkding.AssetTypeSnapshot, Status: linkding.AssetStatusComplete,
		ContentType: linkding.ContentTypeHTML,
	}}
	opts.ProbeCache = newProbeCache(t, cachePath)
	snapshots, err := SyncSnapshots(context.Background(), fresh, opts)
	if err != nil {
		t.Fatalf("second SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 2 {
		t.Errorf("recent bookmark was not re-probed: %d asset-list requests, want 2", got)
	}
	if _, ok := snapshots[7]; !ok {
		t.Errorf("snapshot that appeared after the bookmark was cached is missing: %v", snapshots)
	}
}

// TestSyncSnapshots_ProbeCacheRechecksAfterWindow covers the bound on a stale
// "no snapshot" answer, for a bookmark old enough that the freshness rule does
// not apply.
func TestSyncSnapshots_ProbeCacheRechecksAfterWindow(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	bookmarks := probeBookmarks(now)

	opts := SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}

	later := now.Add(25 * time.Hour)
	opts.Now = func() time.Time { return later }
	opts.ProbeCache = newProbeCache(t, cachePath)
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("second SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 4 {
		t.Errorf("recheck window did not expire: %d asset-list requests, want 4", got)
	}
}

// TestSyncSnapshots_ProbeCacheReasksAfterEdit covers bookmarks whose content
// changed, which may bring a new archive with it.
func TestSyncSnapshots_ProbeCacheReasksAfterEdit(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	bookmarks := probeBookmarks(now)

	opts := SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}

	bookmarks[0].DateModified = now.Add(time.Minute)
	opts.ProbeCache = newProbeCache(t, cachePath)
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("second SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 3 {
		t.Errorf("edited bookmark was not re-probed: %d asset-list requests, want 3", got)
	}
}

// TestSyncSnapshots_ProbeCacheRetriesFailedDownload covers a snapshot that
// exists but could not be fetched: the answer is not "no snapshot", so the next
// build must ask again instead of trusting the cache.
func TestSyncSnapshots_ProbeCacheRetriesFailedDownload(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{
		assets: map[int64][]linkding.BookmarkAsset{
			1: {{ID: 10, AssetType: linkding.AssetTypeSnapshot, Status: linkding.AssetStatusComplete, ContentType: linkding.ContentTypeHTML}},
		},
		failDownloads: true,
	}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	bookmarks := probeBookmarks(now)[:1]

	opts := SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}
	api.failDownloads = false
	opts.ProbeCache = newProbeCache(t, cachePath)
	snapshots, err := SyncSnapshots(context.Background(), bookmarks, opts)
	if err != nil {
		t.Fatalf("second SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != 2 {
		t.Errorf("failed download was cached as a miss: %d asset-list requests, want 2", got)
	}
	if _, ok := snapshots[1]; !ok {
		t.Errorf("snapshot was not downloaded on retry: %v", snapshots)
	}
}

// TestProbeCache_PruneDropsVanishedBookmarks covers a bookmark that left the
// snapshot: its entry must not accumulate.
func TestProbeCache_PruneDropsVanishedBookmarks(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "probe.json")
	cache := newProbeCache(t, path)
	cache.Record(linkding.Bookmark{ID: 1}, false, now)
	cache.Record(linkding.Bookmark{ID: 2}, false, now)
	cache.Prune([]linkding.Bookmark{{ID: 1}})
	if err := cache.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded := newProbeCache(t, path)
	if reloaded.Len() != 1 {
		t.Errorf("cache holds %d entries after prune, want 1", reloaded.Len())
	}
	if _, ok := reloaded.entries[2]; ok {
		t.Errorf("entry for a bookmark no longer in the snapshot survived the prune")
	}
}

// TestLoadProbeCache_SurvivesUnreadableFile covers the failure that must not
// break a build: a corrupt cache only costs a full probe.
func TestLoadProbeCache_SurvivesUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.json")
	if err := os.WriteFile(path, []byte("{not json"), 0644); err != nil {
		t.Fatal(err)
	}
	cache, err := LoadProbeCache(path)
	if err != nil {
		t.Fatalf("LoadProbeCache on corrupt file: %v", err)
	}
	if cache.Len() != 0 {
		t.Errorf("corrupt cache produced %d entries, want 0", cache.Len())
	}
	if !cache.ShouldProbe(linkding.Bookmark{ID: 1}, time.Now(), time.Hour) {
		t.Errorf("bookmark is not probed with an empty cache")
	}
}

// TestLoadProbeCache_RoundTrips keeps the on-disk format honest: a cache written
// by one build is the cache the next build reads.
func TestLoadProbeCache_RoundTrips(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	path := filepath.Join(t.TempDir(), "probe.json")
	cache := newProbeCache(t, path)
	// Old enough that the freshness rule does not apply, so only the recorded
	// answer decides.
	bookmark := linkding.Bookmark{ID: 42, DateModified: now.Add(-30 * 24 * time.Hour)}
	cache.Record(bookmark, false, now)
	if err := cache.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries map[int64]probeEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("cache is not valid JSON: %v", err)
	}
	if entries[42].ProbedAt.IsZero() {
		t.Errorf("probe time was not recorded: %+v", entries[42])
	}

	reloaded := newProbeCache(t, path)
	if reloaded.ShouldProbe(bookmark, now.Add(time.Hour), 24*time.Hour) {
		t.Errorf("a recorded miss inside the recheck window is probed again")
	}
}

// TestSyncSnapshots_ProbeBudgetSpreadsTheSweep covers the spike the budget
// exists to remove: when a whole collection's answers age out together, one
// build must not take them all on.
func TestSyncSnapshots_ProbeBudgetSpreadsTheSweep(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	bookmarks := probeBookmarks(now)
	if _, err := SyncSnapshots(context.Background(), bookmarks, SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: newProbeCache(t, cachePath),
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}

	// The answers age out together.
	later := now.Add(25 * time.Hour)
	opts := SnapshotOptions{
		OutputDir:   out,
		Client:      client,
		ProbeCache:  newProbeCache(t, cachePath),
		Recheck:     24 * time.Hour,
		ProbeBudget: 1,
		Now:         func() time.Time { return later },
	}
	before := api.lists.Load()
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("budgeted run: %v", err)
	}
	if got := api.lists.Load() - before; got != 1 {
		t.Errorf("budgeted run probed %d bookmarks, want 1", got)
	}

	// The next build takes the remaining one, so a sweep always progresses.
	opts.ProbeCache = newProbeCache(t, cachePath)
	before = api.lists.Load()
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("second budgeted run: %v", err)
	}
	if got := api.lists.Load() - before; got != 1 {
		t.Errorf("second budgeted run probed %d bookmarks, want 1", got)
	}
	opts.ProbeCache = newProbeCache(t, cachePath)
	before = api.lists.Load()
	if _, err := SyncSnapshots(context.Background(), bookmarks, opts); err != nil {
		t.Fatalf("third budgeted run: %v", err)
	}
	if got := api.lists.Load() - before; got != 0 {
		t.Errorf("sweep repeated work: %d probes after every answer was refreshed, want 0", got)
	}
}

// TestSyncSnapshots_ProbeBudgetNeverDefersNewBookmarks keeps the guarantees the
// budget must not touch: a bookmark the cache has never seen is always probed,
// so a cold start and a newly saved link are not queued behind the sweep.
func TestSyncSnapshots_ProbeBudgetNeverDefersNewBookmarks(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	bookmarks := probeBookmarks(now)

	if _, err := SyncSnapshots(context.Background(), bookmarks, SnapshotOptions{
		OutputDir:   t.TempDir(),
		Client:      client,
		ProbeCache:  newProbeCache(t, filepath.Join(t.TempDir(), "probe.json")),
		Recheck:     24 * time.Hour,
		ProbeBudget: 1,
		Now:         func() time.Time { return now },
	}); err != nil {
		t.Fatalf("cold SyncSnapshots: %v", err)
	}
	if got := api.lists.Load(); got != int64(len(bookmarks)) {
		t.Errorf("cold start with a budget probed %d bookmarks, want %d", got, len(bookmarks))
	}
}

// TestSyncSnapshots_ProbeBudgetAlwaysRechecksRecentBookmarks covers the case the
// budget could silently break: a link saved minutes ago and archived right after
// is re-probed on every build, even when the budget is spent on older answers.
func TestSyncSnapshots_ProbeBudgetAlwaysRechecksRecentBookmarks(t *testing.T) {
	now := time.Now()
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{}}
	client := snapshotClient(t, api)
	cachePath := filepath.Join(t.TempDir(), "probe.json")
	out := t.TempDir()
	old := probeBookmarks(now)

	cache := newProbeCache(t, cachePath)
	if _, err := SyncSnapshots(context.Background(), old, SnapshotOptions{
		OutputDir:  out,
		Client:     client,
		ProbeCache: cache,
		Recheck:    24 * time.Hour,
		Now:        func() time.Time { return now },
	}); err != nil {
		t.Fatalf("first SyncSnapshots: %v", err)
	}

	// A link saved in the last hour, already asked about once an hour ago, next
	// to the two answers that just aged out.
	later := now.Add(25 * time.Hour)
	fresh := linkding.Bookmark{ID: 9, DateAdded: later.Add(-time.Hour), DateModified: later.Add(-time.Hour)}
	cache = newProbeCache(t, cachePath)
	cache.Record(fresh, false, later.Add(-time.Hour))
	if err := cache.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	opts := SnapshotOptions{
		OutputDir:   out,
		Client:      client,
		ProbeCache:  newProbeCache(t, cachePath),
		Recheck:     24 * time.Hour,
		ProbeBudget: 1,
		Now:         func() time.Time { return later },
	}
	before := api.lists.Load()
	if _, err := SyncSnapshots(context.Background(), append(append([]linkding.Bookmark{}, old...), fresh), opts); err != nil {
		t.Fatalf("budgeted SyncSnapshots: %v", err)
	}
	if got := api.lists.Load() - before; got != 2 {
		t.Errorf("budgeted run probed %d bookmarks, want 2 (the recent bookmark plus one due answer)", got)
	}
}
