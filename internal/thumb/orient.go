package thumb

import (
	"bytes"
	"image"

	"github.com/rwcarlsen/goexif/exif"
)

// readOrientation returns the EXIF orientation (1..8) of the image bytes, or 1
// when no orientation is recorded or the format carries no EXIF. Works for JPEG
// and TIFF-based files, which includes most camera RAW formats (CR2, NEF, ARW,
// DNG, …), whose previews are stored unrotated.
func readOrientation(data []byte) int {
	x, err := exif.Decode(bytes.NewReader(data))
	if err != nil {
		return 1
	}
	tag, err := x.Get(exif.Orientation)
	if err != nil {
		return 1
	}
	v, err := tag.Int(0)
	if err != nil || v < 1 || v > 8 {
		return 1
	}
	return v
}

// applyOrientation returns src transformed to display upright for the given
// EXIF orientation value.
func applyOrientation(src image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// Destination size: orientations 5..8 swap the axes.
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	// srcAt maps destination coordinates back to source coordinates.
	var srcAt func(x, y int) (int, int)
	switch orientation {
	case 2: // mirror horizontal
		srcAt = func(x, y int) (int, int) { return w - 1 - x, y }
	case 3: // rotate 180
		srcAt = func(x, y int) (int, int) { return w - 1 - x, h - 1 - y }
	case 4: // mirror vertical
		srcAt = func(x, y int) (int, int) { return x, h - 1 - y }
	case 5: // transpose (mirror + rotate 270 CW)
		srcAt = func(x, y int) (int, int) { return y, x }
	case 6: // rotate 90 CW
		srcAt = func(x, y int) (int, int) { return y, h - 1 - x }
	case 7: // transverse (mirror + rotate 90 CW)
		srcAt = func(x, y int) (int, int) { return w - 1 - y, h - 1 - x }
	case 8: // rotate 270 CW
		srcAt = func(x, y int) (int, int) { return w - 1 - y, x }
	}

	// Fast path: the thumbnail pipeline always lands here with an *image.RGBA;
	// copy 4-byte pixels directly instead of going through color interfaces.
	if s, ok := src.(*image.RGBA); ok {
		for y := range dh {
			drow := dst.Pix[y*dst.Stride : y*dst.Stride+dw*4]
			for x := range dw {
				sx, sy := srcAt(x, y)
				si := s.PixOffset(b.Min.X+sx, b.Min.Y+sy)
				copy(drow[x*4:x*4+4], s.Pix[si:si+4])
			}
		}
		return dst
	}

	for y := range dh {
		for x := range dw {
			sx, sy := srcAt(x, y)
			dst.Set(x, y, src.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}
