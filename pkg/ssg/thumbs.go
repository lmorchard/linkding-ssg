package ssg

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/image/draw"

	"github.com/lmorchard/linkding-ssg/pkg/linkding"
)

// Thumbnail sizing. A card renders its preview at roughly 150 CSS pixels wide
// and 288 on a phone; at 2x that is 300-576 device pixels, and 320 covers the
// common case at a quarter of the weight of a 1,200-pixel original.
const (
	thumbWidth = 320
	thumbQual  = 78
)

// thumbRel is where a preview's thumbnail lives, derived from the source
// filename so it is stable across builds: static/thumbs/<shard>/<name>.jpg
func ShardedThumbPath(rawURL string) string {
	name := ExtractAssetFilename(rawURL)
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(name))
	shard := hex.EncodeToString(sum[:1])
	base := name
	for _, ext := range []string{".jpeg", ".jpg", ".png", ".gif"} {
		if len(base) > len(ext) && equalFold(base[len(base)-len(ext):], ext) {
			base = base[:len(base)-len(ext)]
			break
		}
	}
	return filepath.Join("static", "thumbs", shard, base+".jpg")
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// thumbResult is one preview's thumbnail, memoised per build.
type thumbResult struct {
	Rel     string // site-relative path, empty when no thumbnail is available
	W, H    int
	created bool
}

// syncThumbs generates a thumbnail for every preview the build references,
// reusing any already on disk. It runs before rendering so templates only ever
// look up results. Sources it cannot decode (webp) keep their original image.
func (g *Generator) syncThumbs(bookmarks []linkding.Bookmark) error {
	seen := make(map[string]bool, len(bookmarks))
	var jobs []string
	for _, b := range bookmarks {
		if b.PreviewImageURL == "" || seen[b.PreviewImageURL] {
			continue
		}
		seen[b.PreviewImageURL] = true
		jobs = append(jobs, b.PreviewImageURL)
	}
	if len(jobs) == 0 {
		return nil
	}

	concurrency := g.opts.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	work := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	generated, reused, skipped := 0, 0, 0
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rawURL := range work {
				res := g.makeThumb(rawURL)
				mu.Lock()
				switch {
				case res.Rel == "":
					skipped++
				case res.created:
					generated++
				default:
					reused++
				}
				g.thumbs.Store(rawURL, res)
				mu.Unlock()
			}
		}()
	}
	for _, rawURL := range jobs {
		work <- rawURL
	}
	close(work)
	wg.Wait()

	log.Printf("Thumbnails: %d generated, %d already cached, %d left as-is (%dx%d)",
		generated, reused, skipped, thumbWidth, thumbWidth)
	return nil
}

// makeThumb returns the thumbnail for one preview, writing it if needed.
func (g *Generator) makeThumb(rawURL string) thumbResult {
	res := thumbResult{}
	srcRel := ShardedAssetPath(rawURL)
	dstRel := ShardedThumbPath(rawURL)
	if srcRel == "" || dstRel == "" {
		return res
	}
	src := filepath.Join(g.opts.OutputDir, srcRel)
	dst := filepath.Join(g.opts.OutputDir, dstRel)

	if fi, err := os.Stat(dst); err == nil {
		if cfg, _, err := decodeConfigFile(dst); err == nil {
			res.Rel, res.W, res.H = dstRel, cfg.Width, cfg.Height
			return res
		}
		_ = fi
	}

	srcFile, err := os.Open(src)
	if err != nil {
		return res // no cached original: card keeps its plain <img>
	}
	img, _, err := image.Decode(srcFile)
	srcFile.Close()
	if err != nil {
		return res // undecodable here (webp): keep the original
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= thumbWidth {
		// Already small enough: re-encoding would only lose quality, so publish
		// the original bytes under the thumbnail path.
		if err := copyFileIfChanged(src, dst); err != nil {
			log.Printf("thumb: copying %s: %v", srcRel, err)
			return res
		}
		res.Rel, res.W, res.H = dstRel, w, h
		res.created = true
		return res
	}
	th := h * thumbWidth / w
	if th < 1 {
		th = 1
	}
	dstImg := image.NewRGBA(image.Rect(0, 0, thumbWidth, th))
	draw.CatmullRom.Scale(dstImg, dstImg.Bounds(), img, bounds, draw.Over, nil)

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		log.Printf("thumb: mkdir for %s: %v", dstRel, err)
		return res
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		log.Printf("thumb: create %s: %v", dstRel, err)
		return res
	}
	if err := jpeg.Encode(f, dstImg, &jpeg.Options{Quality: thumbQual}); err != nil {
		f.Close()
		os.Remove(tmp)
		log.Printf("thumb: encode %s: %v", dstRel, err)
		return res
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return res
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		log.Printf("thumb: rename %s: %v", dstRel, err)
		return res
	}
	g.written.Add(1)
	res.Rel, res.W, res.H = dstRel, thumbWidth, th
	res.created = true
	return res
}

// previewThumb reports the thumbnail for a preview URL, if one exists.
func (g *Generator) previewThumb(rawURL string) (string, int, int, bool) {
	if rawURL == "" {
		return "", 0, 0, false
	}
	if v, ok := g.thumbs.Load(rawURL); ok {
		r := v.(thumbResult)
		return r.Rel, r.W, r.H, r.Rel != ""
	}
	return "", 0, 0, false
}

// decodeConfigFile reads an image's dimensions from its header.
func decodeConfigFile(path string) (image.Config, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return image.Config{}, "", err
	}
	defer f.Close()
	return image.DecodeConfig(f)
}

// copyFileIfChanged writes src to dst unless the content already matches.
func copyFileIfChanged(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(dst); err == nil && len(old) == len(data) && string(old) == string(data) {
		return nil
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}
