package boards

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"unicode"
	"unicode/utf8"

	"github.com/benwiebe/udb-plugin-library/fonts/notoemoji"
	"github.com/benwiebe/udb-plugin-library/fonts/notosanssymbols"
	"github.com/benwiebe/udb-plugin-library/fonts/notosanssymbols2"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// countdownIcon rasterizes a single Unicode symbol into an 8x8 transparent image.
func countdownIcon(value string, colour color.Color) (image.Image, error) {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) != 1 {
		return nil, fmt.Errorf("countdown: icon must be a single Unicode symbol")
	}
	r, _ := utf8.DecodeRuneInString(value)
	if unicode.IsSpace(r) || unicode.IsControl(r) {
		return nil, fmt.Errorf("countdown: icon must be a visible symbol")
	}
	for _, f := range []*opentype.Font{notoemoji.Font(), notosanssymbols2.Font(), notosanssymbols.Font()} {
		index, err := f.GlyphIndex(&sfnt.Buffer{}, r)
		if err != nil || index == 0 {
			continue
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 32, DPI: 72})
		if err != nil {
			return nil, fmt.Errorf("countdown: icon font: %w", err)
		}
		bounds, mask, point, _, ok := face.Glyph(fixed.Point26_6{}, r)
		if !ok || bounds.Empty() {
			face.Close()
			continue
		}
		glyph := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
		draw.DrawMask(glyph, glyph.Bounds(), image.NewUniform(colour), image.Point{}, mask, point, draw.Over)
		face.Close()
		w, h := bounds.Dx(), bounds.Dy()
		if w >= h {
			h = max(1, (h*8+w/2)/w)
			w = 8
		} else {
			w = max(1, (w*8+h/2)/h)
			h = 8
		}
		out := image.NewRGBA(image.Rect(0, 0, 8, 8))
		rect := image.Rect((8-w)/2, (8-h)/2, (8-w)/2+w, (8-h)/2+h)
		xdraw.CatmullRom.Scale(out, rect, glyph, glyph.Bounds(), draw.Over, nil)
		return out, nil
	}
	return nil, fmt.Errorf("countdown: icon %q is not supported by the bundled symbol fonts", value)
}
