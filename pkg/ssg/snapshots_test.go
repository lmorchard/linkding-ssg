package ssg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// snapshotAPI serves the two asset endpoints of a fake Linkding instance: the
// asset list per bookmark and the asset download. Bodies are "snapshot-<asset>".
type snapshotAPI struct {
	assets    map[int64][]linkding.BookmarkAsset
	lists     atomic.Int64
	downloads atomic.Int64
	// failDownloads makes the download endpoint answer 500, so a test can cover
	// a snapshot that exists but cannot be fetched.
	failDownloads bool
}

func (api *snapshotAPI) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// api/bookmarks/{id}/assets/[{asset}/download]
		if len(parts) < 4 || parts[0] != "api" || parts[1] != "bookmarks" || parts[3] != "assets" {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			http.Error(w, "Bad bookmark id", http.StatusBadRequest)
			return
		}

		if len(parts) == 4 {
			api.lists.Add(1)
			_ = json.NewEncoder(w).Encode(linkding.BookmarkAssetListResponse{
				Count:   len(api.assets[id]),
				Results: api.assets[id],
			})
			return
		}
		if len(parts) == 6 && parts[5] == "download" {
			api.downloads.Add(1)
			if api.failDownloads {
				http.Error(w, "Server error", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte("snapshot-" + parts[4]))
			return
		}
		http.Error(w, "Not found", http.StatusNotFound)
	})
}

// snapshotClient points a client at a fake asset API, closing its server when
// the test ends.
func snapshotClient(t *testing.T, api *snapshotAPI) *linkding.Client {
	t.Helper()
	server := httptest.NewServer(api.handler(t))
	t.Cleanup(server.Close)
	client, err := linkding.NewClient(linkding.ClientOptions{BaseURL: server.URL, Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func snapshotBookmarks() []linkding.Bookmark {
	return []linkding.Bookmark{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
}

func TestSyncSnapshots_DownloadsAndCaches(t *testing.T) {
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{
		1: {{ID: 11, Bookmark: 1, AssetType: linkding.AssetTypeSnapshot, ContentType: linkding.ContentTypeHTML, Status: linkding.AssetStatusComplete}},
		2: {{ID: 21, Bookmark: 2, AssetType: linkding.AssetTypeSnapshot, ContentType: linkding.ContentTypeHTML, Status: "pending"}},
		3: {{ID: 31, Bookmark: 3, AssetType: "upload", ContentType: linkding.ContentTypePDF, Status: linkding.AssetStatusComplete}},
		4: {{ID: 41, Bookmark: 4, AssetType: linkding.AssetTypeSnapshot, ContentType: linkding.ContentTypePDF, Status: linkding.AssetStatusComplete}},
	}}
	server := httptest.NewServer(api.handler(t))
	defer server.Close()

	client, err := linkding.NewClient(linkding.ClientOptions{BaseURL: server.URL, Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	opts := SnapshotOptions{OutputDir: outDir, Client: client, Concurrency: 2}

	snaps, err := SyncSnapshots(context.Background(), snapshotBookmarks(), opts)
	if err != nil {
		t.Fatalf("SyncSnapshots failed: %v", err)
	}

	// Only the completed snapshot assets of bookmarks 1 (HTML) and 4 (PDF) count.
	if len(snaps) != 2 {
		t.Fatalf("expected snapshots for 2 bookmarks, got %v", snaps)
	}
	for id, want := range map[int64]string{
		1: filepath.Join("static", "snapshots", "01", "1.html"),
		4: filepath.Join("static", "snapshots", "04", "4.pdf"),
	} {
		if got := snaps[id]; got != want {
			t.Errorf("bookmark %d: expected %q, got %q", id, want, got)
		}
	}
	body, err := os.ReadFile(filepath.Join(outDir, snaps[1]))
	if err != nil {
		t.Fatalf("reading downloaded snapshot: %v", err)
	}
	if string(body) != "snapshot-11" {
		t.Errorf("unexpected snapshot body %q", string(body))
	}
	if got := api.downloads.Load(); got != 2 {
		t.Errorf("expected 2 downloads, got %d", got)
	}

	// A second build keeps the cached files and downloads nothing again.
	listsBefore := api.lists.Load()
	again, err := SyncSnapshots(context.Background(), snapshotBookmarks(), opts)
	if err != nil {
		t.Fatalf("second SyncSnapshots failed: %v", err)
	}
	if len(again) != 2 {
		t.Errorf("cached snapshots were forgotten: %v", again)
	}
	if got := api.downloads.Load(); got != 2 {
		t.Errorf("cached snapshots were downloaded again: %d downloads", got)
	}
	if got := api.lists.Load() - listsBefore; got != 2 {
		t.Errorf("expected the 2 bookmarks without a cached snapshot to be probed, got %d probes", got)
	}
}

func TestGenerate_LinksDownloadedSnapshots(t *testing.T) {
	api := &snapshotAPI{assets: map[int64][]linkding.BookmarkAsset{
		1: {{ID: 11, Bookmark: 1, AssetType: linkding.AssetTypeSnapshot, ContentType: linkding.ContentTypeHTML, Status: linkding.AssetStatusComplete}},
	}}
	server := httptest.NewServer(api.handler(t))
	defer server.Close()

	bookmarks := []linkding.Bookmark{{
		ID:          1,
		URL:         "https://example.com/archived",
		Title:       "Archived",
		DateCreated: time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC),
	}}
	newGen := func(download bool) (*Generator, string) {
		outDir := filepath.Join(t.TempDir(), "dist")
		gen, err := NewGenerator(GeneratorOptions{
			OutputDir: outDir,
			PagesDir:  filepath.Join(t.TempDir(), "none"),
		})
		if err != nil {
			t.Fatalf("NewGenerator failed: %v", err)
		}
		snapshots := map[int64]string{}
		if download {
			client, err := linkding.NewClient(linkding.ClientOptions{BaseURL: server.URL, Token: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			snapshots, err = SyncSnapshots(context.Background(), bookmarks, SnapshotOptions{
				OutputDir: outDir,
				Client:    client,
			})
			if err != nil {
				t.Fatalf("SyncSnapshots failed: %v", err)
			}
		}
		if _, err := gen.Generate(bookmarks, Build{Snapshots: snapshots}); err != nil {
			t.Fatalf("Generate failed: %v", err)
		}
		return gen, outDir
	}

	_, outDir := newGen(true)
	const want = "/static/snapshots/01/1.html"
	page, err := os.ReadFile(filepath.Join(outDir, "b", "000", "1", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), want) {
		t.Errorf("bookmark page does not link to the local snapshot %s", want)
	}
	card, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(card), want) {
		t.Errorf("bookmark card does not link to the local snapshot %s", want)
	}

	// The flag is opt-in: without it no snapshot is fetched and no link appears.
	_, plainDir := newGen(false)
	plain, err := os.ReadFile(filepath.Join(plainDir, "b", "000", "1", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "/static/snapshots/") {
		t.Error("a build without --download-assets linked to a local snapshot")
	}
}

func TestSnapshotDigest(t *testing.T) {
	base := map[int64]string{1: "static/snapshots/01/1.html"}
	grown := map[int64]string{
		1: "static/snapshots/01/1.html",
		2: "static/snapshots/02/2.html",
	}

	if SnapshotDigest(base) == SnapshotDigest(grown) {
		t.Error("adding a snapshot did not change the digest")
	}
	if SnapshotDigest(grown) != SnapshotDigest(grown) {
		t.Error("digest is not stable for the same set")
	}
	if SnapshotDigest(nil) != SnapshotDigest(map[int64]string{}) {
		t.Error("nil and empty snapshot sets should hash alike")
	}
}
