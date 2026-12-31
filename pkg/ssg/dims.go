package ssg

import (
	"image"
	_ "image/gif"  // register decoders for DecodeConfig: previews are jpg/png in
	_ "image/jpeg" // practice, and gif costs one import; unknown formats (webp)
	_ "image/png"  // fall through to "no dimensions" rather than an error.
	"os"
	"path/filepath"
)

// assetDim is one cached asset's intrinsic size, remembered per build.
type assetDim struct {
	W, H int
	OK   bool
}

// previewDims reports the intrinsic size of a cached preview. Cards render at a
// fraction of the stored width, so without these attributes the browser cannot
// reserve space and the text below each preview shifts when the image arrives.
//
// Results are memoised: the same preview can appear on a tag page, a month page
// and the front page, and the decoder reads only the file header anyway.
func (g *Generator) previewDims(rawURL string) (int, int, bool) {
	if rawURL == "" {
		return 0, 0, false
	}
	if v, ok := g.dims.Load(rawURL); ok {
		d := v.(assetDim)
		return d.W, d.H, d.OK
	}

	d := assetDim{}
	if rel := ShardedAssetPath(rawURL); rel != "" {
		if f, err := os.Open(filepath.Join(g.opts.OutputDir, rel)); err == nil {
			if cfg, _, err := image.DecodeConfig(f); err == nil {
				d = assetDim{W: cfg.Width, H: cfg.Height, OK: true}
			}
			f.Close()
		}
	}
	g.dims.Store(rawURL, d)
	return d.W, d.H, d.OK
}
