package thumb

// Full-frame decoding for the photo viewer. Unlike Generate (square tiles),
// DecodeView keeps the frame's aspect ratio and decodes at roughly screen
// resolution — the native scaled decoder stops at the smallest DCT scale that
// still covers the viewport, so a 45MP photo costs a few-MP decode, not a
// full-resolution one.

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"github.com/rwcarlsen/goexif/exif"
	xdraw "golang.org/x/image/draw"
)

// ViewMeta is the shooting metadata shown in the viewer's info panel. Empty
// fields simply were not recorded by the camera.
type ViewMeta struct {
	Width, Height int // source frame pixels (EXIF when present, else decoded)
	Camera        string
	Lens          string
	Exposure      string
	Aperture      string
	ISO           string
	Focal         string
	Taken         string
}

// DecodeView decodes the image at path for on-screen viewing: the frame's
// short side targets at least viewPx (or the source's own size when smaller),
// with EXIF orientation applied and shooting metadata extracted. RAW files use
// their best embedded preview via the ranged reader.
func DecodeView(path string, viewPx int) (*image.RGBA, ViewMeta, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if isRawExt(ext) {
		if src, exifBlocks, err := rawPreviewImage(path, viewPx); err == nil {
			img := viewFinish(src, exifBlocks[0])
			return img, extractMeta(exifBlocks, img.Bounds().Size()), nil
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ViewMeta{}, err
	}
	half := max(viewPx/2, 1) // decodeJPEG/decodeAnyImage target 2×size
	var src image.Image
	switch {
	case isRawExt(ext):
		src, err = decodeRawPreview(data, viewPx)
	case bytes.HasPrefix(data, jpegSOI):
		src, err = decodeJPEG(data, half)
	default:
		src, err = decodeAnyImage(data, half)
	}
	if err != nil {
		return nil, ViewMeta{}, err
	}
	img := viewFinish(src, data)
	return img, extractMeta([][]byte{data}, img.Bounds().Size()), nil
}

// viewFinish converts to RGBA and applies EXIF orientation from exif bytes.
func viewFinish(src image.Image, exif []byte) *image.RGBA {
	rgba := toRGBA(src)
	if oriented, ok := applyOrientation(rgba, readOrientation(exif)).(*image.RGBA); ok {
		return oriented
	}
	return rgba
}

// extractMeta merges shooting metadata from one or more TIFF/JPEG EXIF blocks
// (CR3 splits camera identity and exposure between CMT1 and CMT2).
func extractMeta(blocks [][]byte, decoded image.Point) ViewMeta {
	m := ViewMeta{Width: decoded.X, Height: decoded.Y}
	for _, b := range blocks {
		if len(b) == 0 {
			continue
		}
		x, err := exif.Decode(bytes.NewReader(b))
		if err != nil {
			continue
		}
		str := func(f exif.FieldName) string {
			t, err := x.Get(f)
			if err != nil {
				return ""
			}
			s, err := t.StringVal()
			if err != nil {
				return ""
			}
			return strings.TrimSpace(s)
		}
		if m.Camera == "" {
			m.Camera = strings.TrimSpace(str(exif.Make) + " " + str(exif.Model))
		}
		if m.Lens == "" {
			if s := str(exif.LensModel); strings.Trim(s, "- ") != "" {
				m.Lens = s
			}
		}
		if m.Taken == "" {
			m.Taken = str(exif.DateTimeOriginal)
		}
		if m.Exposure == "" {
			if t, err := x.Get(exif.ExposureTime); err == nil {
				if n, d, err := t.Rat2(0); err == nil && d > 0 {
					if n == 1 {
						m.Exposure = fmt.Sprintf("1/%d s", d)
					} else {
						m.Exposure = fmt.Sprintf("%.1f s", float64(n)/float64(d))
					}
				}
			}
		}
		if m.Aperture == "" {
			if t, err := x.Get(exif.FNumber); err == nil {
				if n, d, err := t.Rat2(0); err == nil && d > 0 && n > 0 {
					m.Aperture = fmt.Sprintf("f/%.1f", float64(n)/float64(d))
				}
			}
		}
		if m.ISO == "" {
			if t, err := x.Get(exif.ISOSpeedRatings); err == nil {
				if v, err := t.Int(0); err == nil && v > 0 {
					m.ISO = fmt.Sprintf("ISO %d", v)
				}
			}
		}
		if m.Focal == "" {
			if t, err := x.Get(exif.FocalLength); err == nil {
				if n, d, err := t.Rat2(0); err == nil && d > 0 && n > 0 {
					m.Focal = fmt.Sprintf("%.0f mm", float64(n)/float64(d))
				}
			}
		}
		// Real sensor dimensions beat the (possibly downscaled) decode size.
		if t, err := x.Get(exif.PixelXDimension); err == nil {
			if w, err := t.Int(0); err == nil && w > m.Width {
				m.Width = w
				if t, err := x.Get(exif.PixelYDimension); err == nil {
					if h, err := t.Int(0); err == nil {
						m.Height = h
					}
				}
			}
		}
	}
	return m
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok {
		return r
	}
	b := src.Bounds()
	r := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	xdraw.Draw(r, r.Bounds(), src, b.Min, xdraw.Src)
	return r
}
