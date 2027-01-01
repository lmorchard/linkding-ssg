package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lmorchard/linkding-ssg/pkg/config"
	"github.com/lmorchard/linkding-ssg/pkg/linkding"
	"github.com/lmorchard/linkding-ssg/pkg/pagefind"
	"github.com/lmorchard/linkding-ssg/pkg/server"
	"github.com/lmorchard/linkding-ssg/pkg/ssg"
	"github.com/lmorchard/linkding-ssg/pkg/storage"
	"github.com/lmorchard/linkding-ssg/templates"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	// Load optional .env file if present
	if err := config.LoadEnv(".env"); err != nil {
		log.Printf("Warning: failed to read .env file: %v", err)
	}
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	command := os.Args[1]
	args := os.Args[2:]

	var err error
	switch command {
	case "backup":
		err = runBackup(args)
	case "build":
		err = runBuild(args)
	case "eject":
		err = runEject(args)
	case "index":
		err = runIndex(args)
	case "serve":
		err = runServe(args)
	case "sync":
		err = runSync(args)
	case "version", "-v", "--version":
		fmt.Printf("linkding-ssg %s (commit: %s, built: %s)\n", version, commit, date)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", command)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func printUsage() {
	fmt.Printf(`linkding-ssg - Backup Linkding bookmarks and generate a stable static HTML site

Commands:
  backup   Fetch bookmarks from Linkding API and save snapshot to JSON
  build    Generate static HTML site from local JSON snapshot
  eject    Export embedded templates and static assets to data/ for customization
  index    Index the generated static site using Pagefind
  serve    Start a local static HTTP preview server
  sync     Run full pipeline (backup -> build -> index)
Environment Variables & .env Configuration:
  LINKDING_URL            Linkding base URL (e.g. https://bookmarks.example.com)
  LINKDING_TOKEN          Linkding REST API token
  LINKDING_PAGE_SIZE      Page size for API fetches (default: 100)
  LINKDING_FULL_BACKUP    Force full backup (true/false)
  LINKDING_SNAPSHOT_PATH  Snapshot JSON file path (default: data/bookmarks.json)
  LINKDING_OUTPUT_DIR     Static site output directory (default: dist)
  LINKDING_BASE_URL       Site base URL prefix (e.g. / or /bookmarks/)
  LINKDING_RECENT_LIMIT   Recent bookmarks count on home page (default: 50)
  LINKDING_RSS_LIMIT      Recent bookmarks count in RSS feeds (default: 15)
  LINKDING_SITE_TITLE     Site title for headers and feeds (default: Bookmarks)
  LINKDING_TEMPLATES_DIR  Custom templates override directory (default: data/templates if present)
  LINKDING_STATIC_DIR     Custom static assets override directory (default: data/static if present)
  LINKDING_PAGES_DIR      Custom markdown pages directory (default: data/pages if present)
  LINKDING_ASSET_DIRS     Comma-separated directories to search for local favicons/previews
  LINKDING_CONCURRENCY    Worker concurrency for site generation (default: CPU count)
  LINKDING_PAGEFIND_PATH  Custom path to pagefind binary (default: auto/embedded)
  LINKDING_AUTO_INDEX     Run Pagefind search indexing after build (true/false)
  LINKDING_HISTORY_DAYS   Days an incremental build re-renders, from the last full build (default: 30; 0 = always full)
  LINKDING_SHARED_ONLY    Only back up and render bookmarks marked as shared (true/false)
  LINKDING_DOWNLOAD_ASSETS Download archived bookmark snapshots into the site (true/false)
`)
}
func getEnvOrDefault(key, fallback string) string {
	if val := os.Getenv(key); strings.TrimSpace(val) != "" {
		return val
	}
	return fallback
}

func getEnvIntOrDefault(key string, fallback int) int {
	if val := os.Getenv(key); strings.TrimSpace(val) != "" {
		if parsed, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return parsed
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		if parsed, err := time.ParseDuration(val); err == nil {
			return parsed
		}
	}
	return fallback
}

func getEnvBoolOrDefault(key string, fallback bool) bool {
	if val := os.Getenv(key); strings.TrimSpace(val) != "" {
		lower := strings.ToLower(strings.TrimSpace(val))
		if lower == "1" || lower == "true" || lower == "yes" {
			return true
		}
		if lower == "0" || lower == "false" || lower == "no" {
			return false
		}
	}
	return fallback
}

func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	apiURL := fs.String("url", getEnvOrDefault("LINKDING_URL", ""), "Linkding base URL (or LINKDING_URL env)")
	token := fs.String("token", getEnvOrDefault("LINKDING_TOKEN", ""), "Linkding API token (or LINKDING_TOKEN env)")
	output := fs.String("output", getEnvOrDefault("LINKDING_SNAPSHOT_PATH", "data/bookmarks.json"), "Path to snapshot JSON output file (or LINKDING_SNAPSHOT_PATH env)")
	pageSize := fs.Int("page-size", getEnvIntOrDefault("LINKDING_PAGE_SIZE", 100), "Number of bookmarks to fetch per API request (or LINKDING_PAGE_SIZE env)")
	forceFull := fs.Bool("full", getEnvBoolOrDefault("LINKDING_FULL_BACKUP", false), "Force a full backup instead of incremental (or LINKDING_FULL_BACKUP env)")
	sharedOnly := fs.Bool("shared-only", getEnvBoolOrDefault("LINKDING_SHARED_ONLY", false), "Only back up bookmarks marked as shared (or LINKDING_SHARED_ONLY env)")
	fs.Parse(args)
	if *apiURL == "" || *token == "" {
		return fmt.Errorf("both --url and --token (or LINKDING_URL and LINKDING_TOKEN env vars) are required")
	}

	log.Printf("Connecting to Linkding at %s...", *apiURL)
	client, err := linkding.NewClient(linkding.ClientOptions{
		BaseURL:    *apiURL,
		Token:      *token,
		SharedOnly: *sharedOnly,
	})
	if err != nil {
		return fmt.Errorf("creating API client: %w", err)
	}
	if *sharedOnly {
		log.Println("Only backing up shared bookmarks (--shared-only)")
	}

	ctx := context.Background()
	var bookmarks []linkding.Bookmark

	// Check for existing snapshot for incremental sync
	var existingBookmarks []linkding.Bookmark
	knownIDs := make(map[int64]struct{})
	if !*forceFull {
		if prevSnapshot, err := storage.LoadSnapshot(*output); err == nil && len(prevSnapshot.Bookmarks) > 0 {
			if prevSnapshot.SharedOnly != *sharedOnly {
				// Merging across modes would either keep private bookmarks in a
				// shared-only snapshot or miss older unshared ones, so resync.
				log.Printf("Existing snapshot shared-only mode (%t) differs from requested (%t). Forcing full backup...", prevSnapshot.SharedOnly, *sharedOnly)
				*forceFull = true
			} else {
				existingBookmarks = prevSnapshot.Bookmarks
				for _, b := range existingBookmarks {
					knownIDs[b.ID] = struct{}{}
				}
				log.Printf("Found existing snapshot with %d bookmarks. Running incremental backup...", len(existingBookmarks))
			}
		}
	}

	if len(knownIDs) > 0 {
		fetchedNew, err := client.FetchBookmarksIncremental(ctx, *pageSize, func(b linkding.Bookmark) bool {
			_, found := knownIDs[b.ID]
			return found
		}, func(fetched, total int) {
			log.Printf("Fetched %d new/recent bookmarks (total upstream: %d)...", fetched, total)
		})
		if err != nil {
			return fmt.Errorf("fetching incremental bookmarks: %w", err)
		}

		log.Printf("Fetched %d new bookmarks. Merging with %d existing bookmarks...", len(fetchedNew), len(existingBookmarks))
		bookmarks = storage.MergeBookmarks(fetchedNew, existingBookmarks)
	} else {
		if *forceFull {
			log.Println("Starting full backup...")
		} else {
			log.Println("No existing snapshot found. Starting full initial backup...")
		}
		var err error
		bookmarks, err = client.FetchAllBookmarks(ctx, *pageSize, func(fetched, total int) {
			if total > 0 {
				percent := float64(fetched) / float64(total) * 100
				log.Printf("Fetched %d / %d bookmarks (%.1f%%)...", fetched, total, percent)
			} else {
				log.Printf("Fetched %d bookmarks...", fetched)
			}
		})
		if err != nil {
			return fmt.Errorf("fetching bookmarks: %w", err)
		}
	}
	log.Printf("Successfully fetched %d bookmarks. Writing atomic snapshot to %s...", len(bookmarks), *output)
	if err := storage.SaveSnapshot(*output, *apiURL, *sharedOnly, bookmarks); err != nil {
		return fmt.Errorf("saving snapshot: %w", err)
	}

	log.Printf("Backup complete: %s (%d bookmarks)", *output, len(bookmarks))
	return nil
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	input := fs.String("input", getEnvOrDefault("LINKDING_SNAPSHOT_PATH", "data/bookmarks.json"), "Path to snapshot JSON file (or LINKDING_SNAPSHOT_PATH env)")
	outputDir := fs.String("output-dir", getEnvOrDefault("LINKDING_OUTPUT_DIR", "dist"), "Directory to write static HTML site (or LINKDING_OUTPUT_DIR env)")
	baseURL := fs.String("base-url", getEnvOrDefault("LINKDING_BASE_URL", ""), "Base URL path prefix (or LINKDING_BASE_URL env)")
	siteURL := fs.String("site-url", getEnvOrDefault("LINKDING_SITE_URL", ""), "Absolute origin the site is served from, for feeds, canonical links and the sitemap (or LINKDING_SITE_URL env)")
	recentLimit := fs.Int("recent-limit", getEnvIntOrDefault("LINKDING_RECENT_LIMIT", 50), "Number of bookmarks to show on home page (or LINKDING_RECENT_LIMIT env)")
	rssLimit := fs.Int("rss-limit", getEnvIntOrDefault("LINKDING_RSS_LIMIT", 15), "Number of recent items to include in RSS feeds (or LINKDING_RSS_LIMIT env)")
	siteTitle := fs.String("site-title", getEnvOrDefault("LINKDING_SITE_TITLE", "Bookmarks"), "Site title for RSS feeds (or LINKDING_SITE_TITLE env)")
	templatesDir := fs.String("templates-dir", getEnvOrDefault("LINKDING_TEMPLATES_DIR", ""), "Optional custom directory for overriding HTML templates (or LINKDING_TEMPLATES_DIR env)")
	staticDir := fs.String("static-dir", getEnvOrDefault("LINKDING_STATIC_DIR", ""), "Optional custom directory for overriding static assets (or LINKDING_STATIC_DIR env)")
	pagesDir := fs.String("pages-dir", getEnvOrDefault("LINKDING_PAGES_DIR", ""), "Optional custom directory for markdown pages (or LINKDING_PAGES_DIR env)")
	concurrency := fs.Int("concurrency", getEnvIntOrDefault("LINKDING_CONCURRENCY", 0), "Number of parallel workers (default CPU count, or LINKDING_CONCURRENCY env)")
	assetDirsStr := fs.String("asset-dirs", getEnvOrDefault("LINKDING_ASSET_DIRS", ""), "Comma-separated local directories to search for favicons and preview images (or LINKDING_ASSET_DIRS env)")
	token := fs.String("token", getEnvOrDefault("LINKDING_TOKEN", ""), "Linkding API token for downloading remote assets (or LINKDING_TOKEN env)")
	downloadAssets := fs.Bool("download-assets", getEnvBoolOrDefault("LINKDING_DOWNLOAD_ASSETS", false), "Download archived bookmark snapshots into the site (or LINKDING_DOWNLOAD_ASSETS env)")
	snapshotRecheck := fs.Duration("snapshot-recheck", getEnvDuration("LINKDING_SNAPSHOT_RECHECK", 24*time.Hour),
		"How long to trust a \"no archived snapshot\" answer before asking again; 0 asks every build (or LINKDING_SNAPSHOT_RECHECK env)")
	probeCachePath := fs.String("probe-cache", getEnvOrDefault("LINKDING_PROBE_CACHE", ""),
		"File remembering which bookmarks were already asked for snapshots; empty derives it from the snapshot path, \"off\" disables it (or LINKDING_PROBE_CACHE env)")
	probeBudget := fs.Int("snapshot-probe-budget", getEnvIntOrDefault("LINKDING_SNAPSHOT_PROBE_BUDGET", 3000),
		"Re-probe at most this many bookmarks whose cached answer aged out, oldest first; 0 re-probes all of them (or LINKDING_SNAPSHOT_PROBE_BUDGET env)")
	dimCachePath := fs.String("dim-cache", getEnvOrDefault("LINKDING_DIM_CACHE", ""),
		"File remembering preview and thumbnail sizes; empty derives it from the snapshot path, \"off\" disables it (or LINKDING_DIM_CACHE env)")
	pagefindPath := fs.String("pagefind-path", getEnvOrDefault("LINKDING_PAGEFIND_PATH", ""), "Path to pagefind executable (or LINKDING_PAGEFIND_PATH env)")
	runIndexer := fs.Bool("index", getEnvBoolOrDefault("LINKDING_AUTO_INDEX", false), "Run Pagefind indexer automatically after build (or LINKDING_AUTO_INDEX env)")
	skipUnchanged := fs.Bool("skip-unchanged", false, "Skip the build and index when nothing changed since the last complete build")
	historyDays := fs.Int("history-days", getEnvIntOrDefault("LINKDING_HISTORY_DAYS", 30),
		"Days of bookmarks an incremental build re-renders, counted back from the last full build; 0 renders everything every time (or LINKDING_HISTORY_DAYS env)")
	fullBuild := fs.Bool("full-build", false, "Render every page and move the history boundary forward")
	sharedOnly := fs.Bool("shared-only", getEnvBoolOrDefault("LINKDING_SHARED_ONLY", false), "Only render bookmarks marked as shared (or LINKDING_SHARED_ONLY env)")
	fs.Parse(args)
	if *historyDays < 0 {
		return fmt.Errorf("--history-days must be 0 or more, got %d", *historyDays)
	}
	snapshot, err := storage.LoadSnapshot(*input)
	if err != nil {
		return fmt.Errorf("loading snapshot: %w", err)
	}
	log.Printf("Loaded %d bookmarks (exported at %s)", len(snapshot.Bookmarks), snapshot.ExportedAt.Format("2006-01-02 15:04:05"))

	bookmarks := snapshot.Bookmarks
	if *sharedOnly {
		bookmarks = filterShared(bookmarks)
		log.Printf("Filtered to %d shared bookmarks (excluded %d unshared).", len(bookmarks), len(snapshot.Bookmarks)-len(bookmarks))
	}

	// Archived snapshots live behind the API of the server the snapshot came
	// from; older snapshots that predate server_url fall back to LINKDING_URL.
	apiURL := snapshot.ServerURL
	if apiURL == "" {
		apiURL = getEnvOrDefault("LINKDING_URL", "")
	}
	if *downloadAssets && (apiURL == "" || *token == "") {
		return fmt.Errorf("--download-assets needs the Linkding URL the snapshot was taken from and an API token (--token or LINKDING_TOKEN)")
	}

	generator, err := ssg.NewGenerator(ssg.GeneratorOptions{
		OutputDir:    *outputDir,
		BaseURL:      *baseURL,
		SiteURL:      *siteURL,
		RecentLimit:  *recentLimit,
		RSSLimit:     *rssLimit,
		SiteTitle:    *siteTitle,
		TemplatesDir: *templatesDir,
		StaticDir:    *staticDir,
		PagesDir:     *pagesDir,
		Concurrency:  *concurrency,
		AssetDirs:    parseCommaDirs(*assetDirsStr),
		ApiToken:     *token,
		DimCache:     openDimCache(*dimCachePath, *input),
	})
	if err != nil {
		return fmt.Errorf("initializing generator: %w", err)
	}

	// Sync archived snapshots before deciding whether to build: the set of
	// snapshots is a build input, since bookmark pages link to them.
	snapshots := make(map[int64]string)
	if *downloadAssets {
		client, err := linkding.NewClient(linkding.ClientOptions{BaseURL: apiURL, Token: *token})
		if err != nil {
			return fmt.Errorf("creating snapshot client: %w", err)
		}
		synced, err := ssg.SyncSnapshots(context.Background(), bookmarks, ssg.SnapshotOptions{
			OutputDir:   *outputDir,
			Client:      client,
			Concurrency: *concurrency,
			ProbeCache:  openProbeCache(*probeCachePath, *input),
			Recheck:     *snapshotRecheck,
			ProbeBudget: *probeBudget,
		})
		if err != nil {
			log.Printf("Warning: snapshot sync encountered errors: %v", err)
		}
		snapshots = synced

	}

	extras := []string{
		"program=" + programDigest(),
		fmt.Sprintf("index=%t", *runIndexer),
		"pagefind-path=" + *pagefindPath,
		fmt.Sprintf("shared-only=%t", *sharedOnly),
		fmt.Sprintf("download-assets=%t", *downloadAssets),
		"snapshots=" + ssg.SnapshotDigest(snapshots),
	}
	site, err := generator.SiteFingerprint(extras...)
	if err != nil {
		return fmt.Errorf("fingerprinting build inputs: %w", err)
	}
	last, haveLast := ssg.ReadHistory(*outputDir)
	plan := decideBuild(time.Now(), *historyDays, *fullBuild, site, last, haveLast, bookmarks)

	fingerprint, err := generator.Fingerprint(bookmarks, append(extras,
		"kind="+string(plan.Kind),
		"boundary="+plan.Split.Boundary.Format(time.RFC3339Nano),
	)...)
	if err != nil {
		return fmt.Errorf("fingerprinting build inputs: %w", err)
	}
	if *skipUnchanged && ssg.ReadFingerprint(*outputDir) == fingerprint {
		log.Printf("Nothing changed since the last complete build into %s; skipping build and index.", *outputDir)
		return nil
	}
	if err := ssg.ClearFingerprint(*outputDir); err != nil {
		return fmt.Errorf("clearing build fingerprint: %w", err)
	}
	if plan.Kind != buildIncremental {
		if err := ssg.ClearHistory(*outputDir); err != nil {
			return fmt.Errorf("clearing history boundary: %w", err)
		}
	}

	log.Printf("Build kind: %s (%s).", plan.Kind, plan.Reason)
	if plan.Kind != buildSingle {
		log.Printf("History boundary: %s.", plan.Split.Boundary.Format(time.RFC3339))
	}
	log.Printf("Generating static site into %s...", *outputDir)
	rendered, err := generator.Generate(bookmarks, ssg.Build{
		Scope:        plan.Render,
		MergeHistory: plan.HistoryPages > 0,
		// Only a build that rendered every page can tell which pages are stale.
		Prune:     plan.Kind != buildIncremental,
		Snapshots: snapshots,
	})
	if err != nil {
		return fmt.Errorf("generating site: %w", err)
	}
	log.Printf("Static HTML site generation complete: %d permalinks, %d month pages and %d tag pages rendered.",
		rendered.Permalinks, rendered.Months, rendered.Tags)
	if err := openDimCacheSave(generator); err != nil {
		log.Printf("Warning: %v", err)
	}

	if *runIndexer {
		if err := indexSearch(generator, bookmarks, plan, *outputDir, *pagefindPath); err != nil {
			return err
		}
	}

	if plan.Kind == buildFull {
		if err := ssg.WriteHistory(*outputDir, ssg.History{
			Boundary: plan.Split.Boundary,
			MaxID:    plan.MaxID,
			Days:     *historyDays,
			Site:     site,

			HistoryPages: plan.HistoryPages,
		}); err != nil {
			return fmt.Errorf("recording history boundary: %w", err)
		}
	}
	if err := ssg.WriteFingerprint(*outputDir, fingerprint); err != nil {
		return fmt.Errorf("recording build fingerprint: %w", err)
	}
	return nil
}

// indexSearch builds the search bundles the plan calls for: pagefind-history
// on a full build that has history pages, and pagefind every time. Any other
// build kind but incremental leaves no history bundle behind.
func indexSearch(generator *ssg.Generator, bookmarks []linkding.Bookmark, plan buildPlan, outputDir, pagefindPath string) error {
	ctx := context.Background()
	recent, history, err := generator.SearchPages(bookmarks, plan.Split)
	if err != nil {
		return err
	}
	switch {
	case plan.Kind == buildFull && len(history) > 0:
		log.Printf("Indexing %d history pages into pagefind-history...", len(history))
		if err := pagefind.IndexPages(ctx, pagefind.PagesOptions{
			SiteDir: outputDir, Pages: history, Bundle: "pagefind-history", PagefindPath: pagefindPath,
		}); err != nil {
			return fmt.Errorf("indexing history: %w", err)
		}
	case plan.Kind != buildIncremental:
		if err := os.RemoveAll(filepath.Join(outputDir, "pagefind-history")); err != nil {
			return fmt.Errorf("removing the history index: %w", err)
		}
	}
	log.Printf("Indexing %d recent pages into pagefind...", len(recent))
	if err := pagefind.IndexPages(ctx, pagefind.PagesOptions{
		SiteDir: outputDir, Pages: recent, Bundle: "pagefind", PagefindPath: pagefindPath,
	}); err != nil {
		return fmt.Errorf("indexing recent pages: %w", err)
	}
	log.Println("Search indexing complete!")
	return nil
}

// programDigest identifies the running binary by content, so that an upgrade
// rebuilds the site even when the version string is unchanged ("dev" builds).
// Templates and static assets are embedded, so this covers them too.
func programDigest() string {
	path, err := os.Executable()
	if err != nil {
		return version + "+" + commit
	}
	f, err := os.Open(path)
	if err != nil {
		return version + "+" + commit
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return version + "+" + commit
	}
	return hex.EncodeToString(h.Sum(nil))
}

func runIndex(args []string) error {
	fs := flag.NewFlagSet("index", flag.ExitOnError)
	siteDir := fs.String("site-dir", getEnvOrDefault("LINKDING_OUTPUT_DIR", "dist"), "Directory of static site to index (or LINKDING_OUTPUT_DIR env)")
	pagefindPath := fs.String("pagefind-path", getEnvOrDefault("LINKDING_PAGEFIND_PATH", ""), "Path to pagefind executable (or LINKDING_PAGEFIND_PATH env)")
	fs.Parse(args)
	if _, split := ssg.ReadHistory(*siteDir); split {
		return fmt.Errorf("%s has a history boundary, so its search is split into pagefind/ and pagefind-history/; "+
			"run build --index (add --full-build to rebuild both) instead of index", *siteDir)
	}
	log.Printf("Indexing static site in %s using Pagefind...", *siteDir)
	if err := pagefind.IndexSite(context.Background(), pagefind.IndexOptions{
		SiteDir:      *siteDir,
		PagefindPath: *pagefindPath,
	}); err != nil {
		return err
	}
	log.Println("Search indexing complete!")
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	siteDir := fs.String("site-dir", getEnvOrDefault("LINKDING_OUTPUT_DIR", "dist"), "Directory to serve (or LINKDING_OUTPUT_DIR env)")
	addr := fs.String("addr", getEnvOrDefault("LINKDING_SERVE_ADDR", ":8080"), "Address and port to bind (or LINKDING_SERVE_ADDR env)")
	fs.Parse(args)

	return server.Serve(*siteDir, *addr)
}

func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	apiURL := fs.String("url", getEnvOrDefault("LINKDING_URL", ""), "Linkding base URL (or LINKDING_URL env)")
	token := fs.String("token", getEnvOrDefault("LINKDING_TOKEN", ""), "Linkding API token (or LINKDING_TOKEN env)")
	dataSnapshot := fs.String("snapshot", getEnvOrDefault("LINKDING_SNAPSHOT_PATH", "data/bookmarks.json"), "Path to snapshot JSON file (or LINKDING_SNAPSHOT_PATH env)")
	outputDir := fs.String("output-dir", getEnvOrDefault("LINKDING_OUTPUT_DIR", "dist"), "Directory to write static HTML site (or LINKDING_OUTPUT_DIR env)")
	baseURL := fs.String("base-url", getEnvOrDefault("LINKDING_BASE_URL", ""), "Base URL path prefix (or LINKDING_BASE_URL env)")
	siteURL := fs.String("site-url", getEnvOrDefault("LINKDING_SITE_URL", ""), "Absolute origin the site is served from, for feeds, canonical links and the sitemap (or LINKDING_SITE_URL env)")
	forceFull := fs.Bool("full", getEnvBoolOrDefault("LINKDING_FULL_BACKUP", false), "Force a full backup instead of incremental (or LINKDING_FULL_BACKUP env)")
	rssLimit := fs.Int("rss-limit", getEnvIntOrDefault("LINKDING_RSS_LIMIT", 15), "Number of recent items to include in RSS feeds (or LINKDING_RSS_LIMIT env)")
	siteTitle := fs.String("site-title", getEnvOrDefault("LINKDING_SITE_TITLE", "Bookmarks"), "Site title for RSS feeds (or LINKDING_SITE_TITLE env)")
	concurrency := fs.Int("concurrency", getEnvIntOrDefault("LINKDING_CONCURRENCY", 0), "Number of parallel workers (or LINKDING_CONCURRENCY env)")
	pagesDir := fs.String("pages-dir", getEnvOrDefault("LINKDING_PAGES_DIR", ""), "Optional custom directory for markdown pages (or LINKDING_PAGES_DIR env)")
	assetDirsStr := fs.String("asset-dirs", getEnvOrDefault("LINKDING_ASSET_DIRS", ""), "Comma-separated local directories to search for favicons and preview images (or LINKDING_ASSET_DIRS env)")
	pagefindPath := fs.String("pagefind-path", getEnvOrDefault("LINKDING_PAGEFIND_PATH", ""), "Path to pagefind executable (or LINKDING_PAGEFIND_PATH env)")
	skipIndex := fs.Bool("skip-index", false, "Skip Pagefind search indexing step")
	force := fs.Bool("force", false, "Rebuild and reindex even when nothing changed since the last complete build")
	historyDays := fs.Int("history-days", getEnvIntOrDefault("LINKDING_HISTORY_DAYS", 30),
		"Days of bookmarks an incremental build re-renders, counted back from the last full build; 0 renders everything every time (or LINKDING_HISTORY_DAYS env)")
	fullBuild := fs.Bool("full-build", false, "Render every page and move the history boundary forward")
	sharedOnly := fs.Bool("shared-only", getEnvBoolOrDefault("LINKDING_SHARED_ONLY", false), "Only back up and render bookmarks marked as shared (or LINKDING_SHARED_ONLY env)")
	downloadAssets := fs.Bool("download-assets", getEnvBoolOrDefault("LINKDING_DOWNLOAD_ASSETS", false), "Download archived bookmark snapshots into the site (or LINKDING_DOWNLOAD_ASSETS env)")
	snapshotRecheck := fs.Duration("snapshot-recheck", getEnvDuration("LINKDING_SNAPSHOT_RECHECK", 24*time.Hour),
		"How long to trust a \"no archived snapshot\" answer before asking again; 0 asks every build (or LINKDING_SNAPSHOT_RECHECK env)")
	probeCachePath := fs.String("probe-cache", getEnvOrDefault("LINKDING_PROBE_CACHE", ""),
		"File remembering which bookmarks were already asked for snapshots; empty derives it from the snapshot path, \"off\" disables it (or LINKDING_PROBE_CACHE env)")
	probeBudget := fs.Int("snapshot-probe-budget", getEnvIntOrDefault("LINKDING_SNAPSHOT_PROBE_BUDGET", 3000),
		"Re-probe at most this many bookmarks whose cached answer aged out, oldest first; 0 re-probes all of them (or LINKDING_SNAPSHOT_PROBE_BUDGET env)")
	dimCachePath := fs.String("dim-cache", getEnvOrDefault("LINKDING_DIM_CACHE", ""),
		"File remembering preview and thumbnail sizes; empty derives it from the snapshot path, \"off\" disables it (or LINKDING_DIM_CACHE env)")
	fs.Parse(args)

	backupArgs := []string{"--url", *apiURL, "--token", *token, "--output", *dataSnapshot}
	if *forceFull {
		backupArgs = append(backupArgs, "--full")
	}
	// Pass explicitly so a CLI --shared-only=false overrides LINKDING_SHARED_ONLY.
	backupArgs = append(backupArgs, fmt.Sprintf("--shared-only=%t", *sharedOnly))
	if err := runBackup(backupArgs); err != nil {
		return err
	}
	buildArgs := []string{
		"--input", *dataSnapshot,
		"--output-dir", *outputDir,
		"--base-url", *baseURL,
		"--site-url", *siteURL,
		fmt.Sprintf("--rss-limit=%d", *rssLimit),
		fmt.Sprintf("--site-title=%s", *siteTitle),
		fmt.Sprintf("--concurrency=%d", *concurrency),
		fmt.Sprintf("--history-days=%d", *historyDays),
		fmt.Sprintf("--shared-only=%t", *sharedOnly),
		fmt.Sprintf("--download-assets=%t", *downloadAssets),
		"--snapshot-recheck=" + snapshotRecheck.String(),
		fmt.Sprintf("--probe-cache=%s", *probeCachePath),
		fmt.Sprintf("--snapshot-probe-budget=%d", *probeBudget),
		fmt.Sprintf("--dim-cache=%s", *dimCachePath),
	}
	if *fullBuild {
		buildArgs = append(buildArgs, "--full-build")
	}
	if *pagesDir != "" {
		buildArgs = append(buildArgs, "--pages-dir", *pagesDir)
	}
	if *pagefindPath != "" {
		buildArgs = append(buildArgs, "--pagefind-path", *pagefindPath)
	}
	if *assetDirsStr != "" {
		buildArgs = append(buildArgs, "--asset-dirs", *assetDirsStr)
	}
	if *token != "" {
		buildArgs = append(buildArgs, "--token", *token)
	}
	if !*skipIndex {
		buildArgs = append(buildArgs, "--index")
	}
	if !*force {
		buildArgs = append(buildArgs, "--skip-unchanged")
	}
	return runBuild(buildArgs)
}

func runEject(args []string) error {
	fs := flag.NewFlagSet("eject", flag.ExitOnError)
	targetDir := fs.String("target-dir", "data", "Target directory to export templates/ and static/ into")
	fs.Parse(args)

	log.Printf("Exporting embedded HTML templates and static assets into %s...", *targetDir)
	if err := templates.ExportAssets(*targetDir); err != nil {
		return fmt.Errorf("exporting assets: %w", err)
	}

	log.Printf("Assets successfully ejected!")
	log.Printf("  Templates: %s/templates/", *targetDir)
	log.Printf("  Static:    %s/static/", *targetDir)
	log.Printf("Edit these files to customize your site. linkding-ssg will automatically use them when present.")
	return nil
}

// openProbeCache loads the probe cache that keeps a build from asking about the
// whole collection again. A cache that cannot be read only costs probes, so a
// failure is logged and the build probes everything.
func openProbeCache(path, snapshotPath string) *ssg.ProbeCache {
	if path == "off" {
		return nil
	}
	if path == "" {
		path = filepath.Join(filepath.Dir(snapshotPath), ".snapshot-probe-cache.json")
	}
	cache, err := ssg.LoadProbeCache(path)
	if err != nil {
		log.Printf("Warning: %v (probing every bookmark)", err)
		return nil
	}
	return cache
}

// openDimCache loads the cache of image sizes so rendering does not decode the
// header of every preview on every build. An unreadable file costs one build
// of decoding, never wrong output, so it is not an error.
func openDimCache(path, snapshotPath string) *ssg.DimCache {
	if path == "off" {
		return nil
	}
	if path == "" {
		path = filepath.Join(filepath.Dir(snapshotPath), ".asset-dim-cache.json")
	}
	return ssg.LoadDimCache(path)
}

// openDimCacheSave persists the sizes this build decoded, for the next one.
func openDimCacheSave(g *ssg.Generator) error {
	if err := g.SaveDimCache(); err != nil {
		return fmt.Errorf("saving image size cache: %w", err)
	}
	return nil
}

func parseCommaDirs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var res []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res
}

func filterShared(bookmarks []linkding.Bookmark) []linkding.Bookmark {
	filtered := make([]linkding.Bookmark, 0, len(bookmarks))
	for _, b := range bookmarks {
		if b.Shared {
			filtered = append(filtered, b)
		}
	}
	return filtered
}
