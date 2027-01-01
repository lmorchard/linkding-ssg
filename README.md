# linkding-ssg

A fast, self-contained Go CLI to periodically back up bookmarks from a [linkding](https://linkding.link/) instance to a local JSON snapshot and generate a static HTML archive with stable date URLs, tag folders, sharded individual permalinks, and [Pagefind](https://pagefind.app/) full-text client-side search.

---

## Features

- **Linkding API Client**: Fetches all bookmarks using limit/offset pagination with automatic retry and exponential backoff.
- **Atomic Backup Snapshot**: Stores your entire collection into `data/bookmarks.json` atomically (via temporary file + rename), eliminating corruption risks.
- **Stable URL Architecture**:
  - `/`: Recent bookmarks (latest 50 links).
  - `/archive/`: Yearly summary grid linking to months.
  - `/archive/YYYY/MM/`: Monthly archive pages (immutable once past).
  - `/tags/`: Tag cloud / index with counts.
  - `/tags/{tag}/`: All bookmarks matching a tag.
  - `/b/{shard}/{id}/`: Sharded canonical permalinks (`/b/012/12345/`) ensuring clean filesystem organization even with 30,000+ links.
- **Pagefind Client-side Search**:
  - Automatically indexes bookmark cards and tag filters.
  - Built-in search UI at `/search/`.
  - Runs local `pagefind` binary or falls back to `npx -y pagefind`.
- **Local Dev Server**: Built-in HTTP server (`linkding-ssg serve`) with cache-busting headers for instant preview.
- **Embedded Templates & Styles**: Ships as a single binary with default responsive CSS and dark mode support; customize anytime with `--templates-dir`.

---

## Installation & Build

```bash
go build -o linkding-ssg .
```

---

## CLI Usage

### 1. Backup Bookmarks to JSON

```bash
./linkding-ssg backup \
  --url https://your-linkding-instance.com \
  --token YOUR_API_TOKEN \
  --output data/bookmarks.json
```

Or use a `.env` file (see `.env.example`):
```bash
cp .env.example .env
# Edit LINKDING_URL and LINKDING_TOKEN in .env

./linkding-ssg backup
```

By default, `backup` runs **incrementally** if an existing snapshot exists at `--output`, stopping as soon as it reaches bookmarks already saved locally, then merges the new and existing bookmarks.

To force a full sync of all bookmarks:
```bash
./linkding-ssg backup --full
```

Incremental backup only adds and updates bookmarks. It does not notice bookmarks
deleted in Linkding, so those entries stay in the snapshot and in the built
site. Run `backup --full` (or `sync --full`) to fetch the complete collection
and prune them. A build that covers every page (`--full-build`, or a build with
no history boundary) also deletes the permalink, tag and month directories it no
longer renders, so the next publish removes them from the site. An incremental
build renders a subset and never deletes anything.

To only back up bookmarks marked as **shared** in linkding (e.g. to publish a public link blog):
```bash
./linkding-ssg backup --shared-only
```

The snapshot records whether it was created in shared-only mode. If you switch
modes, the next backup automatically runs a full sync instead of an incremental
one, so private bookmarks aren't kept and shared-only gaps aren't left behind.
Note that, like other edits, un-sharing a bookmark that's already in the
snapshot is only picked up by a `--full` backup. `build --shared-only` renders
only shared bookmarks from any snapshot, and `sync --shared-only` applies both.

### 2. Build the Static Site

Generate HTML into `dist/` directly from the local JSON file (no network calls):

```bash
./linkding-ssg build --input data/bookmarks.json --output-dir dist
```

To configure RSS feed item counts (default 15) or site title:
```bash
./linkding-ssg build --rss-limit 25 --site-title "My Bookmarks"
```

To automatically run Pagefind search indexing after generating HTML:
```bash
./linkding-ssg build --input data/bookmarks.json --output-dir dist --index
```

To bundle Linkding's archived snapshots (SingleFile HTML or PDF) so bookmark
pages link to a local copy next to the Internet Archive link:
```bash
./linkding-ssg build --input data/bookmarks.json --token "$LINKDING_TOKEN" --download-assets
```

Snapshots are fetched from the server recorded in the snapshot's `server_url`,
stored under `dist/static/snapshots/`, and reused on later builds when they are
already present. The snapshot set is a build input: it joins the build
fingerprint, so a snapshot that appears later (even for a bookmark older than the
incremental window) triggers a rebuild and its link shows up.

Linkding has no bulk asset endpoint, so finding a snapshot costs one API request
per bookmark. A build therefore keeps a probe cache next to the snapshot file
(`data/.snapshot-probe-cache.json`) recording which bookmarks it already asked
about. A bookmark is asked again when it is new to the cache, when it was edited,
when a snapshot was found but the file is missing (a retry), when the bookmark
itself is newer than the recheck window, or when its last "no snapshot" answer is
older than the recheck window (`--snapshot-recheck`, 24h by default,
`LINKDING_SNAPSHOT_RECHECK`).

A whole collection's answers are recorded at nearly the same moment, so they
also age out together. `--snapshot-probe-budget` (default 3000,
`LINKDING_SNAPSHOT_PROBE_BUDGET`) caps how many aged-out answers one build
re-probes, taking the oldest first, so the sweep spreads across builds: at the
default and an hourly-ish schedule of ~12 builds a day, a 31k collection is
covered in about a day. Bookmarks that must be asked now — new to the cache,
edited, a failed download to retry, or saved within the recheck window — are
never deferred. `0` re-probes every aged-out answer in one go.

The recheck window is the price of the cache: archiving does not change a
bookmark's `date_modified`, so a snapshot made for a bookmark that the cache
already recorded as unarchived shows up within that window rather than
immediately. Bookmarks added or edited within the window are still probed on
every build, which covers archiving straight after saving a link. To force a
full recheck — after queuing a batch of archives, say — run with
`--snapshot-recheck=0`; `--probe-cache off` disables the cache entirely.

Preview images need `width`/`height` so text below them does not shift as they
load, and thumbnails need theirs too. Reading an image header costs little per
file but adds up across tens of thousands of previews, so decoded sizes are
remembered in `data/.asset-dim-cache.json` and reused while the file's size and
modification time stay the same. A changed asset is measured again; a damaged
cache costs one build of decoding, never a wrong page. `--dim-cache off`
disables it.

If you ejected templates earlier, the link appears
only after refreshing `data/templates/bookmark_card.html` and
`data/templates/bookmark.html` from a fresh `eject`.

### 3. Search Indexing Only

If you regenerated or edited files and only need to re-index:
```bash
./linkding-ssg index --site-dir dist
```

`index` builds one search index from every page, so it refuses a site built
with a history boundary (see §7). Run `build --index` there instead.

### 4. Local Preview Server

Start a local HTTP server at `http://localhost:8080`:
```bash
./linkding-ssg serve --site-dir dist --addr :8080
```
### 5. Customizing Templates & Static Assets (`eject`)

By default, the binary is 100% self-contained and uses embedded templates and CSS. To customize them:

```bash
./linkding-ssg eject
```

This writes the default templates to `data/templates/` and static files to `data/static/`. Once these folders exist in `data/`, `linkding-ssg build` will automatically use them to override the embedded versions.

You can also pass custom paths via CLI flags or environment variables:
```bash
./linkding-ssg build --templates-dir my-templates/ --static-dir my-static/
```

### 6. One-Shot Sync (Backup + Build + Index)

Ideal for cron jobs or automated daily tasks:
```bash
./linkding-ssg sync
```

`sync` is cheap to run often:

- If nothing changed since the last complete build (bookmarks, templates,
  static files, custom pages, options, or the binary itself), it skips the build
  and the search index. The record of that build is
  `dist/.linkding-ssg-build`. Pass `--force` to rebuild anyway.
- When something did change, every page is rendered but only files whose
  content differs are written. Unchanged pages keep their modification time, so
  `rsync -t` uploads just what changed. On a 44k-bookmark site, one new bookmark
  rewrites about 14 files.

### 7. Incremental Builds and History

Old bookmarks rarely change, so by default `build` and `sync` treat everything
older than a **history boundary** as finished, and only re-render recent pages.

- A **full build** renders every page. It then records the boundary (build
  time minus `--history-days`, default 30) in `dist/.linkding-ssg-history`. With
  `--index`, it builds two search indexes: `dist/pagefind-history/` for
  permalinks dated before the boundary, and `dist/pagefind/` for the rest plus
  custom pages.
- An **incremental build** (the default) renders the home page, archive, tag
  index, feeds, search and custom pages. It also renders the permalinks, tag
  pages and month pages (with their neighbours) that hold a bookmark dated on or
  after the boundary. It rebuilds only `dist/pagefind/`. Everything else is left
  as the last full build wrote it. The search page queries both indexes.

The boundary stays where the last full build put it. It does not move forward
day by day, so every bookmark is in exactly one search index. Run a full build
regularly (weekly, say) to move it forward:

```bash
./linkding-ssg sync --full-build
```

A full build also happens automatically when:

- no boundary has been recorded;
- `--history-days` changed;
- templates, static files, custom pages, options or the binary changed;
- a new bookmark is dated before the boundary (an import into the past);
- no bookmark is recent any more.

`--history-days 0` turns all of this off: every build renders everything into
one search index.

Three flags sound alike:

- `--full-build` renders every page;
- `--force` (sync) ignores the "nothing changed" check;
- `--full` fetches every bookmark from Linkding, rather than only new ones.

An incremental backup never sees edits to old bookmarks, so after editing some,
run `sync --full --full-build`. The same goes for any `sync --full` (or
`LINKDING_FULL_BACKUP=true`). An incremental build only notices a bookmark it
has never seen, so these changes wait for the next full build:

- retagging or deleting a recent bookmark (the old tag's page keeps listing it);
- an existing bookmark that reappears or is redated to before the boundary.

If you ejected templates before this feature, update `data/templates/search.html`
from a fresh `eject`. The old page searches only `pagefind/`, which now holds
just the recent bookmarks.

When publishing `dist/` with rsync, exclude the state files and pagefind's
scratch directories:

```bash
rsync -rlt --delete --exclude .linkding-ssg-build --exclude .linkding-ssg-history \
  --exclude .pagefind-src --exclude .pagefind-out dist/ host:/path/
```

---

## Configuration Reference

Every CLI option can be configured via flags, environment variables, or a `.env` file (CLI flags take precedence over `.env`):

| CLI Flag | Environment Variable | Default | Description |
|---|---|---|---|
| `--url` | `LINKDING_URL` | *None (required)* | Base URL of Linkding instance |
| `--token` | `LINKDING_TOKEN` | *None (required)* | REST API token |
| `--page-size` | `LINKDING_PAGE_SIZE` | `100` | API items fetched per request |
| `--full` | `LINKDING_FULL_BACKUP` | `false` | Force full backup instead of incremental |
| `--shared-only` | `LINKDING_SHARED_ONLY` | `false` | Only use bookmarks marked `shared` in Linkding: `backup` fetches only shared ones, `build` renders only shared ones |
| `--output` / `--input` / `--snapshot` | `LINKDING_SNAPSHOT_PATH` | `data/bookmarks.json` | Path to JSON snapshot |
| `--output-dir` / `--site-dir` | `LINKDING_OUTPUT_DIR` | `dist` | Generated HTML output directory |
| `--base-url` | `LINKDING_BASE_URL` | `""` | Site URL prefix (e.g. `/` or `/bookmarks/`) |
| `--site-url` | `LINKDING_SITE_URL` | `""` | Absolute origin, e.g. `https://links.example.com`. Enables absolute feed links with `atom:link rel="self"`, canonical and Open Graph tags, and `sitemap.xml` |
| `--recent-limit` | `LINKDING_RECENT_LIMIT` | `50` | Number of recent items on home page |
| `--rss-limit` | `LINKDING_RSS_LIMIT` | `15` | Number of items in RSS feeds |
| `--site-title` | `LINKDING_SITE_TITLE` | `Bookmarks` | Feed and site header title |
| `--templates-dir` | `LINKDING_TEMPLATES_DIR` | `data/templates` (or embedded) | Path to custom HTML templates |
| `--static-dir` | `LINKDING_STATIC_DIR` | `data/static` (or embedded) | Path to custom static assets |
| `--pages-dir` | `LINKDING_PAGES_DIR` | `data/pages` | Custom markdown pages directory |
| `--asset-dirs` | `LINKDING_ASSET_DIRS` | `""` | Comma-separated paths to local favicons/previews |
| `--download-assets` | `LINKDING_DOWNLOAD_ASSETS` | `false` | Download archived bookmark snapshots (SingleFile/PDF) into the site (`build`, `sync`) |
| `--snapshot-recheck` | `LINKDING_SNAPSHOT_RECHECK` | `24h` | How long the probe cache trusts a "no snapshot" answer; `0` asks every build (`build`, `sync`) |
| `--probe-cache` | `LINKDING_PROBE_CACHE` | `""` | Probe cache file; empty derives it from the snapshot path, `off` disables it (`build`, `sync`) |
| `--snapshot-probe-budget` | `LINKDING_SNAPSHOT_PROBE_BUDGET` | `3000` | Aged-out answers to re-probe per build, oldest first; `0` re-probes all (`build`, `sync`) |
| `--dim-cache` | `LINKDING_DIM_CACHE` | `""` | Image size cache file; empty derives it from the snapshot path, `off` disables it (`build`, `sync`) |
| `--concurrency` | `LINKDING_CONCURRENCY` | System CPU count | Number of parallel worker goroutines |
| `--pagefind-path` | `LINKDING_PAGEFIND_PATH` | Embedded standalone binary | Path to pagefind executable |
| `--index` | `LINKDING_AUTO_INDEX` | `false` | Run Pagefind indexer after build |
| `--history-days` | `LINKDING_HISTORY_DAYS` | `30` | Days of bookmarks an incremental build re-renders, from the last full build; `0` renders everything every time |
| `--full-build` | — | `false` | Render every page and move the history boundary forward |
| `--addr` | `LINKDING_SERVE_ADDR` | `:8080` | Address for `serve` preview |

---

## Container Usage (One-Shot)

The container image runs `sync` (`backup` → `build` → `index`) once and exits, using `/data` for `bookmarks.json` (plus optional `pages/`, `templates/`, `static/`) and `/out` for the generated static site:

```bash
docker build -t linkding-ssg .
docker run --rm \
  -e LINKDING_URL=http://linkding:9090 \
  -e LINKDING_TOKEN=... \
  -v /path/to/data:/data \
  -v /path/to/out:/out \
  linkding-ssg
```

For standalone scheduled use outside an orchestrator, drive the one-shot container from host cron (e.g. `25 */2 * * * docker run --rm ... linkding-ssg`).
