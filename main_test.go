package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/pkg/ssg"
	"github.com/lmorchard/linkding-ssg/pkg/storage"
)

func TestRunBuild_SkipUnchanged(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	bookmarks := []linkding.Bookmark{{
		ID:          1,
		URL:         "https://example.com/",
		Title:       "Example",
		TagNames:    []string{"dev"},
		DateCreated: time.Date(2025, 4, 15, 14, 0, 0, 0, time.UTC),
	}}
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", false, bookmarks); err != nil {
		t.Fatal(err)
	}
	args := []string{"--input", snapshot, "--output-dir", "dist", "--skip-unchanged"}
	index := filepath.Join("dist", "index.html")

	if err := runBuild(args); err != nil {
		t.Fatalf("first build: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(index, old, old); err != nil {
		t.Fatal(err)
	}
	modTime := func() time.Time { return fileModTime(t, index) }

	// A fresh snapshot of the same bookmarks differs only in exported_at.
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", false, bookmarks); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args); err != nil {
		t.Fatalf("unchanged build: %v", err)
	}
	if !modTime().Equal(old) {
		t.Error("an unchanged build rewrote dist/index.html")
	}

	bookmarks[0].Title = "Edited"
	if err := storage.SaveSnapshot(snapshot, "http://linkding.test", false, bookmarks); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args); err != nil {
		t.Fatalf("changed build: %v", err)
	}
	if modTime().Equal(old) {
		t.Error("a changed snapshot did not rebuild")
	}

	// Without --skip-unchanged (as sync --force) the site is always rebuilt, so
	// a page removed from dist/ comes back even though nothing else changed.
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := runBuild(args[:len(args)-1]); err != nil {
		t.Fatalf("forced build: %v", err)
	}
	if _, err := os.Stat(index); err != nil {
		t.Errorf("a build without --skip-unchanged was skipped: %v", err)
	}
}

func fileModTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func saveSnapshot(t *testing.T, path string, bookmarks []linkding.Bookmark) {
	t.Helper()
	if err := storage.SaveSnapshot(path, "http://linkding.test", false, bookmarks); err != nil {
		t.Fatal(err)
	}
}

func TestRunBuild_IncrementalLeavesHistoryAlone(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	now := time.Now().UTC()
	bookmarks := []linkding.Bookmark{
		{ID: 1, URL: "https://old.example/", Title: "Old", TagNames: []string{"old"}, DateCreated: now.AddDate(-1, 0, 0)},
		{ID: 2, URL: "https://recent.example/", Title: "Recent", TagNames: []string{"new"}, DateCreated: now.AddDate(0, 0, -1)},
	}
	saveSnapshot(t, snapshot, bookmarks)
	args := []string{"--input", snapshot, "--output-dir", "dist", "--history-days", "30"}
	oldPermalink := filepath.Join("dist", "b", "000", "1", "index.html")
	oldTag := filepath.Join("dist", "tags", "old", "index.html")

	// 1. With no history recorded, the first build is a full one.
	if err := runBuild(args); err != nil {
		t.Fatalf("first build: %v", err)
	}
	first, ok := ssg.ReadHistory("dist")
	if !ok {
		t.Fatal("a full build recorded no history")
	}
	if first.Days != 30 || first.MaxID != 2 {
		t.Errorf("history = %+v, want 30 days and MaxID 2", first)
	}
	if want := now.AddDate(0, 0, -30); first.Boundary.Sub(want).Abs() > time.Minute {
		t.Errorf("boundary = %s, want about %s", first.Boundary, want)
	}

	// 2. A new recent bookmark: an incremental build leaves history alone.
	for _, path := range []string{oldPermalink, oldTag} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	bookmarks = append(bookmarks, linkding.Bookmark{ID: 3, URL: "https://newer.example/", Title: "Newer", TagNames: []string{"new"}, DateCreated: now})
	saveSnapshot(t, snapshot, bookmarks)
	if err := runBuild(args); err != nil {
		t.Fatalf("incremental build: %v", err)
	}
	for _, path := range []string{oldPermalink, oldTag} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("an incremental build rendered %s", path)
		}
	}
	if _, err := os.Stat(filepath.Join("dist", "b", "000", "3", "index.html")); err != nil {
		t.Errorf("an incremental build skipped the new bookmark: %v", err)
	}
	if again, _ := ssg.ReadHistory("dist"); !again.Boundary.Equal(first.Boundary) {
		t.Errorf("an incremental build moved the boundary from %s to %s", first.Boundary, again.Boundary)
	}

	// 3. --full-build renders history again.
	if err := runBuild(append(args, "--full-build")); err != nil {
		t.Fatalf("forced full build: %v", err)
	}
	if _, err := os.Stat(oldPermalink); err != nil {
		t.Errorf("--full-build did not render history: %v", err)
	}

	// 4. Changing --history-days forces a full build.
	if err := os.Remove(oldPermalink); err != nil {
		t.Fatal(err)
	}
	if err := runBuild([]string{"--input", snapshot, "--output-dir", "dist", "--history-days", "60"}); err != nil {
		t.Fatalf("build with new history days: %v", err)
	}
	if _, err := os.Stat(oldPermalink); err != nil {
		t.Errorf("a change of --history-days did not force a full build: %v", err)
	}
	if h, _ := ssg.ReadHistory("dist"); h.Days != 60 {
		t.Errorf("history days = %d, want 60", h.Days)
	}

	// 5. --history-days 0 turns the feature off and forgets the boundary.
	if err := runBuild([]string{"--input", snapshot, "--output-dir", "dist", "--history-days", "0"}); err != nil {
		t.Fatalf("build with history off: %v", err)
	}
	if _, ok := ssg.ReadHistory("dist"); ok {
		t.Error("--history-days 0 left a history boundary behind")
	}
}

// fragmentURLs decodes every fragment in a pagefind bundle and returns the
// page URLs, sorted.
func fragmentURLs(t *testing.T, bundle string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(bundle, "fragment"))
	if err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, e := range entries {
		f, err := os.Open(filepath.Join(bundle, "fragment", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(zr)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		var frag struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("pagefind_dcd")), &frag); err != nil {
			t.Fatalf("decoding fragment %s: %v", e.Name(), err)
		}
		urls = append(urls, frag.URL)
	}
	slices.Sort(urls)
	return urls
}

func TestRunBuild_SplitsSearchIndex(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	now := time.Now().UTC()
	bookmarks := []linkding.Bookmark{
		{ID: 1, URL: "https://old.example/", Title: "Old", TagNames: []string{"old"}, DateCreated: now.AddDate(-1, 0, 0)},
		{ID: 2, URL: "https://recent.example/", Title: "Recent", TagNames: []string{"new"}, DateCreated: now.AddDate(0, 0, -1)},
	}
	saveSnapshot(t, snapshot, bookmarks)
	args := []string{"--input", snapshot, "--output-dir", "dist", "--history-days", "30", "--index"}
	recentBundle := filepath.Join("dist", "pagefind")
	historyBundle := filepath.Join("dist", "pagefind-history")
	searchPage := func() string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join("dist", "search", "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	assertNoScratch := func() {
		t.Helper()
		for _, dir := range []string{".pagefind-src", ".pagefind-out"} {
			if _, err := os.Stat(filepath.Join("dist", dir)); err == nil {
				t.Errorf("dist/%s was left behind", dir)
			}
		}
	}

	// 1. A full build splits the index at the boundary.
	if err := runBuild(args); err != nil {
		t.Fatalf("full build: %v", err)
	}
	if got, want := fragmentURLs(t, recentBundle), []string{"/b/000/2/"}; !slices.Equal(got, want) {
		t.Errorf("recent bundle = %v, want %v", got, want)
	}
	if got, want := fragmentURLs(t, historyBundle), []string{"/b/000/1/"}; !slices.Equal(got, want) {
		t.Errorf("history bundle = %v, want %v", got, want)
	}
	if !strings.Contains(searchPage(), "pagefind-history") {
		t.Error("the search page does not merge the history bundle")
	}
	if h, _ := ssg.ReadHistory("dist"); h.HistoryPages != 1 {
		t.Errorf("history pages = %d, want 1", h.HistoryPages)
	}
	assertNoScratch()

	// 2. An incremental build rebuilds only the recent bundle.
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	historyFiles, err := filepath.Glob(filepath.Join(historyBundle, "fragment", "*"))
	if err != nil || len(historyFiles) == 0 {
		t.Fatalf("no history fragments: %v", err)
	}
	for _, f := range historyFiles {
		if err := os.Chtimes(f, old, old); err != nil {
			t.Fatal(err)
		}
	}
	bookmarks = append(bookmarks, linkding.Bookmark{ID: 3, URL: "https://newer.example/", Title: "Newer", TagNames: []string{"new"}, DateCreated: now})
	saveSnapshot(t, snapshot, bookmarks)
	if err := runBuild(args); err != nil {
		t.Fatalf("incremental build: %v", err)
	}
	if got, want := fragmentURLs(t, recentBundle), []string{"/b/000/2/", "/b/000/3/"}; !slices.Equal(got, want) {
		t.Errorf("recent bundle = %v, want %v", got, want)
	}
	for _, f := range historyFiles {
		if !fileModTime(t, f).Equal(old) {
			t.Errorf("an incremental build rewrote %s", f)
		}
	}
	if !strings.Contains(searchPage(), "pagefind-history") {
		t.Error("an incremental build stopped merging the history bundle")
	}
	assertNoScratch()

	// 3. --history-days 0: one complete index, no history bundle.
	if err := runBuild([]string{"--input", snapshot, "--output-dir", "dist", "--history-days", "0", "--index"}); err != nil {
		t.Fatalf("single-index build: %v", err)
	}
	if _, err := os.Stat(historyBundle); err == nil {
		t.Error("a single-index build left the history bundle")
	}
	if got, want := fragmentURLs(t, recentBundle), []string{"/b/000/1/", "/b/000/2/", "/b/000/3/"}; !slices.Equal(got, want) {
		t.Errorf("single bundle = %v, want %v", got, want)
	}
	if strings.Contains(searchPage(), "pagefind-history") {
		t.Error("a single-index search page still merges the history bundle")
	}
	assertNoScratch()
}

func TestRunIndex_RefusesASplitSite(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	now := time.Now().UTC()
	saveSnapshot(t, snapshot, []linkding.Bookmark{
		{ID: 1, URL: "https://old.example/", Title: "Old", DateCreated: now.AddDate(-1, 0, 0)},
		{ID: 2, URL: "https://recent.example/", Title: "Recent", DateCreated: now},
	})
	if err := runBuild([]string{"--input", snapshot, "--output-dir", "dist", "--history-days", "30"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ssg.ReadHistory("dist"); !ok {
		t.Fatal("the build recorded no history boundary; the refusal below would prove nothing")
	}

	// index would put every page into dist/pagefind, while the search page
	// also merges pagefind-history, so old bookmarks would show up twice.
	err := runIndex([]string{"--site-dir", "dist"})
	if err == nil || !strings.Contains(err.Error(), "build --index") {
		t.Fatalf("err = %v, want a refusal pointing at build --index", err)
	}
	if _, statErr := os.Stat(filepath.Join("dist", "pagefind")); statErr == nil {
		t.Error("index built dist/pagefind before refusing")
	}

	// With history off, index works as before.
	if err := runBuild([]string{"--input", snapshot, "--output-dir", "dist", "--history-days", "0"}); err != nil {
		t.Fatal(err)
	}
	if err := runIndex([]string{"--site-dir", "dist"}); err != nil {
		t.Fatalf("index on a single-index site: %v", err)
	}
}

func TestRunBackup_SharedOnlyModeSwitchForcesFullFetch(t *testing.T) {
	t.Chdir(t.TempDir())
	now := time.Now().UTC()
	all := []linkding.Bookmark{
		{ID: 1, URL: "https://public.example/", Title: "Public", Shared: true, DateCreated: now},
		{ID: 2, URL: "https://private.example/", Title: "Private", DateCreated: now},
	}
	// The server ignores the undocumented shared filter, so the client has to
	// filter locally.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(linkding.BookmarkListResponse{Count: len(all), Results: all}); err != nil {
			t.Errorf("encoding response: %v", err)
		}
	}))
	defer server.Close()

	snapshot := filepath.Join("data", "bookmarks.json")
	if err := storage.SaveSnapshot(snapshot, server.URL, true, all[:1]); err != nil {
		t.Fatal(err)
	}
	backup := func(sharedOnly bool) linkding.Snapshot {
		t.Helper()
		args := []string{"--url", server.URL, "--token", "secret", "--output", snapshot}
		if sharedOnly {
			args = append(args, "--shared-only")
		}
		if err := runBackup(args); err != nil {
			t.Fatalf("backup (shared-only=%t): %v", sharedOnly, err)
		}
		loaded, err := storage.LoadSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return *loaded
	}

	// An incremental run would stop at the known shared bookmark 1, so fetching
	// the unshared bookmark proves the mode switch forced a full fetch.
	full := backup(false)
	if full.SharedOnly {
		t.Error("snapshot did not record that it holds every bookmark")
	}
	if len(full.Bookmarks) != len(all) {
		t.Errorf("expected %d bookmarks after switching modes, got %d", len(all), len(full.Bookmarks))
	}

	shared := backup(true)
	if !shared.SharedOnly {
		t.Error("snapshot did not record shared-only mode")
	}
	if len(shared.Bookmarks) != 1 || shared.Bookmarks[0].ID != 1 {
		t.Errorf("expected only the shared bookmark, got %+v", shared.Bookmarks)
	}
}

func TestRunBuild_SharedOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	snapshot := filepath.Join("data", "bookmarks.json")
	now := time.Now().UTC()
	bookmarks := []linkding.Bookmark{
		{
			ID:          1,
			URL:         "https://public.example/",
			Title:       "Public Link",
			TagNames:    []string{"public-tag"},
			Shared:      true,
			DateCreated: now.AddDate(0, 0, -1),
		},
		{
			ID:          2,
			URL:         "https://private.example/",
			Title:       "Private Link",
			TagNames:    []string{"private-tag"},
			Shared:      false,
			DateCreated: now,
		},
	}
	saveSnapshot(t, snapshot, bookmarks)

	if err := runBuild([]string{
		"--input", snapshot,
		"--output-dir", "dist",
		"--history-days", "30",
		"--index",
		"--shared-only",
	}); err != nil {
		t.Fatalf("shared-only build: %v", err)
	}

	if _, err := os.Stat(filepath.Join("dist", "b", "000", "1", "index.html")); err != nil {
		t.Errorf("shared bookmark permalink missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join("dist", "b", "000", "2", "index.html")); err == nil {
		t.Error("unshared bookmark permalink was rendered")
	}
	if _, err := os.Stat(filepath.Join("dist", "tags", "private-tag", "index.html")); err == nil {
		t.Error("unshared-only tag page was rendered")
	}

	indexHTML, err := os.ReadFile(filepath.Join("dist", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(indexHTML), "Public Link") {
		t.Error("index.html missing shared bookmark")
	}
	if strings.Contains(string(indexHTML), "Private Link") {
		t.Error("index.html contains unshared bookmark")
	}

	feedXML, err := os.ReadFile(filepath.Join("dist", "feed.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(feedXML), "Private Link") {
		t.Error("feed.xml contains unshared bookmark")
	}

	if got, want := fragmentURLs(t, filepath.Join("dist", "pagefind")), []string{"/b/000/1/"}; !slices.Equal(got, want) {
		t.Errorf("pagefind URLs = %v, want %v", got, want)
	}

	// Toggling shared-only off (via env or flag) changes the site fingerprint,
	// forcing a rebuild even with --skip-unchanged.
	t.Setenv("LINKDING_SHARED_ONLY", "false")
	if err := runBuild([]string{
		"--input", snapshot,
		"--output-dir", "dist",
		"--history-days", "30",
		"--skip-unchanged",
	}); err != nil {
		t.Fatalf("unfiltered rebuild: %v", err)
	}
	if _, err := os.Stat(filepath.Join("dist", "b", "000", "2", "index.html")); err != nil {
		t.Errorf("unfiltered rebuild did not render bookmark 2: %v", err)
	}

	// Enabling via LINKDING_SHARED_ONLY=true triggers a rebuild too.
	t.Setenv("LINKDING_SHARED_ONLY", "true")
	if err := os.Remove(filepath.Join("dist", "index.html")); err != nil {
		t.Fatal(err)
	}
	if err := runBuild([]string{
		"--input", snapshot,
		"--output-dir", "dist",
		"--history-days", "30",
		"--skip-unchanged",
	}); err != nil {
		t.Fatalf("env shared-only rebuild: %v", err)
	}
	filteredIndex, err := os.ReadFile(filepath.Join("dist", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(filteredIndex), "Private Link") {
		t.Error("LINKDING_SHARED_ONLY=true did not filter index.html")
	}
}

func TestRunBuild_DownloadsArchivedSnapshots(t *testing.T) {
	t.Chdir(t.TempDir())
	// The Linkding instance behind the snapshot's server_url serves the asset
	// list and the asset download of a SingleFile snapshot.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bookmarks/1/assets/":
			_ = json.NewEncoder(w).Encode(linkding.BookmarkAssetListResponse{
				Count: 1,
				Results: []linkding.BookmarkAsset{{
					ID: 11, Bookmark: 1, AssetType: linkding.AssetTypeSnapshot,
					ContentType: linkding.ContentTypeHTML, Status: linkding.AssetStatusComplete,
				}},
			})
		case "/api/bookmarks/1/assets/11/download":
			_, _ = w.Write([]byte("<html>archived</html>"))
		default:
			http.Error(w, "Not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	snapshot := filepath.Join("data", "bookmarks.json")
	bookmarks := []linkding.Bookmark{{
		ID:          1,
		URL:         "https://example.com/archived",
		Title:       "Archived",
		DateCreated: time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC),
	}}
	if err := storage.SaveSnapshot(snapshot, server.URL, false, bookmarks); err != nil {
		t.Fatal(err)
	}

	if err := runBuild([]string{
		"--input", snapshot,
		"--output-dir", "dist",
		"--token", "secret",
		"--download-assets",
	}); err != nil {
		t.Fatalf("build with --download-assets: %v", err)
	}

	copied := filepath.Join("dist", "static", "snapshots", "01", "1.html")
	if _, err := os.Stat(copied); err != nil {
		t.Fatalf("snapshot was not downloaded into the site: %v", err)
	}
	page, err := os.ReadFile(filepath.Join("dist", "b", "000", "1", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "/static/snapshots/01/1.html") {
		t.Error("bookmark page does not link to the downloaded snapshot")
	}
}

func TestRunBuild_NewSnapshotForOldBookmarkIsRendered(t *testing.T) {
	t.Chdir(t.TempDir())
	now := time.Now().UTC()
	assets := map[int64][]linkding.BookmarkAsset{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// api/bookmarks/{id}/assets/[{asset}/download]
		id, _ := strconv.ParseInt(parts[2], 10, 64)
		if len(parts) == 4 {
			_ = json.NewEncoder(w).Encode(linkding.BookmarkAssetListResponse{
				Count:   len(assets[id]),
				Results: assets[id],
			})
			return
		}
		_, _ = w.Write([]byte("<html>archived</html>"))
	}))
	defer server.Close()

	snapshot := filepath.Join("data", "bookmarks.json")
	bookmarks := []linkding.Bookmark{
		{ID: 1, URL: "https://example.com/recent", Title: "Recent", DateCreated: now},
		{ID: 2, URL: "https://example.com/old", Title: "Old", DateCreated: now.AddDate(0, 0, -120)},
	}
	if err := storage.SaveSnapshot(snapshot, server.URL, false, bookmarks); err != nil {
		t.Fatal(err)
	}
	// This test pins the fingerprint path: a snapshot appearing for a bookmark
	// older than the incremental window must still be re-rendered. Recheck 0
	// turns the probe cache off, since the cache's own behaviour (including how
	// long it trusts a "no snapshot" answer) is covered in pkg/ssg.
	args := []string{
		"--input", snapshot,
		"--output-dir", "dist",
		"--token", "secret",
		"--download-assets",
		"--snapshot-recheck", "0",
		"--history-days", "30",
		"--skip-unchanged",
	}

	// First build: Linkding has no snapshots yet, so no page links to one.
	if err := runBuild(args); err != nil {
		t.Fatalf("first build: %v", err)
	}
	oldPage := filepath.Join("dist", "b", "000", "2", "index.html")
	if page, err := os.ReadFile(oldPage); err != nil {
		t.Fatal(err)
	} else if strings.Contains(string(page), "/static/snapshots/") {
		t.Fatal("first build linked to a snapshot that does not exist yet")
	}

	// Linkding gains a snapshot for the bookmark outside the incremental window;
	// the next run must notice, rebuild and render the link.
	assets[2] = []linkding.BookmarkAsset{{
		ID: 21, Bookmark: 2, AssetType: linkding.AssetTypeSnapshot,
		ContentType: linkding.ContentTypeHTML, Status: linkding.AssetStatusComplete,
	}}
	if err := runBuild(args); err != nil {
		t.Fatalf("second build: %v", err)
	}
	page, err := os.ReadFile(oldPage)
	if err != nil {
		t.Fatal(err)
	}
	const want = "/static/snapshots/02/2.html"
	if !strings.Contains(string(page), want) {
		t.Errorf("old bookmark page does not link to its new snapshot %s", want)
	}
}
