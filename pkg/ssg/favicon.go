package ssg

import (
	"encoding/binary"
	"path/filepath"

	"github.com/lmorchard/linkding-ssg/templates"
)

// writeFavicon emits /favicon.ico wrapping the embedded avatar PNG in an ICO
// container. Clients that ask for it without reading the page's <link> tags
// (feed readers, crawlers, shell tooling) otherwise get a 404, and ICO has
// allowed a PNG payload since Vista.
func (g *Generator) writeFavicon() error {
	png, err := templates.EmbeddedFS.ReadFile(templates.AvatarURL)
	if err != nil {
		return err
	}

	const (
		headerSize = 6  // reserved(2) type(2) count(2)
		entrySize  = 16 // width, height, palette, reserved, planes, bpp, size, offset
	)
	out := make([]byte, headerSize+entrySize, headerSize+entrySize+len(png))
	binary.LittleEndian.PutUint16(out[2:], 1) // type: icon
	binary.LittleEndian.PutUint16(out[4:], 1) // one image

	entry := out[headerSize:]
	entry[0], entry[1] = 192, 192                                   // 0 would mean 256
	entry[4] = 1                                                    // colour planes
	binary.LittleEndian.PutUint16(entry[6:], 32)                    // bits per pixel
	binary.LittleEndian.PutUint32(entry[8:], uint32(len(png)))      // payload length
	binary.LittleEndian.PutUint32(entry[12:], headerSize+entrySize) // payload offset

	return g.write(filepath.Join(g.opts.OutputDir, "favicon.ico"), append(out, png...))
}
