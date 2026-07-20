// Package thumb decodes images and produces cached, square thumbnails. It
// supports the common raster formats plus camera RAW files (via their embedded
// JPEG previews), honours EXIF orientation, and keeps a JPEG disk cache keyed
// by the source path, modification time and target size.
//
// The pipeline is tuned for gallery throughput: the source file is read once
// (decode and EXIF share the bytes), scaling runs as a chain of cheap 2×
// ApproxBiLinear halvings finished by one small CatmullRom pass (near-CatmullRom
// sharpness at a fraction of its cost), and the cache is stored as JPEG, which
// encodes and decodes much faster than PNG for photographic content.
package thumb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	// Register decoders for the formats the gallery understands.
	_ "image/gif"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// cacheVersion invalidates old cache entries when the rendering rules change
// (v4: halving chain + CatmullRom finish).
const cacheVersion = "v4"

// cacheQuality is the JPEG quality for cached thumbnails.
const cacheQuality = 85

// Generate decodes the image at path and returns a size×size thumbnail: the
// source is EXIF-orientation corrected, center-cropped to a square and scaled.
func Generate(path string, size int) (*image.RGBA, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))

	// RAW files read only the head plus the chosen preview range; the
	// whole-file scan below stays as the fallback.
	if isRawExt(ext) {
		if src, exif, err := rawPreviewImage(path, size); err == nil {
			return finishThumb(src, exif[0], size), nil
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var src image.Image
	switch {
	case isRawExt(ext):
		src, err = decodeRawPreview(data, size)
	case bytes.HasPrefix(data, jpegSOI):
		src, err = decodeJPEG(data, size)
	default:
		src, err = decodeAnyImage(data, size)
	}
	if err != nil {
		return nil, err
	}
	return finishThumb(src, data, size), nil
}

// finishThumb crops/scales the decoded frame and applies EXIF orientation.
// Crop/scale first, then orient the small tile: every EXIF orientation is a
// symmetry of the centre square, so the result is the same, but the transform
// touches size×size pixels instead of copying the full-resolution frame (tens
// of MB per rotated photo when many workers decode at once).
func finishThumb(src image.Image, exifData []byte, size int) *image.RGBA {
	thumbnail := cropScaleSquare(src, size)
	oriented := applyOrientation(thumbnail, readOrientation(exifData))
	if rgba, ok := oriented.(*image.RGBA); ok {
		return rgba
	}
	return thumbnail
}

// disableNativeJPEG forces the pure-Go JPEG decoder (benchmarks and tests).
var disableNativeJPEG bool

// decodeJPEG decodes JPEG bytes into a frame whose short side is roughly 2×size
// or more — plenty for a sharp final downscale — using the platform's scaled
// decoder when available (WIC on Windows decodes at 1/2, 1/4 or 1/8 DCT scale,
// skipping most of the dequantization/IDCT/upsampling work). Falls back to the
// pure-Go full decode on any failure.
func decodeJPEG(data []byte, size int) (image.Image, error) {
	if !disableNativeJPEG {
		if img, ok := decodeScaledNative(data, 2*size); ok {
			return img, nil
		}
	}
	return jpeg.Decode(bytes.NewReader(data))
}

// decodeAnyImage decodes any raster format. The platform decoder is tried
// first — WIC sniffs the container and natively covers PNG, TIFF, BMP, GIF,
// ICO plus codec-pack formats like HEIC/HEIF/AVIF/JXL that the pure-Go
// decoders cannot read at all — then the registered Go decoders.
func decodeAnyImage(data []byte, size int) (image.Image, error) {
	if !disableNativeJPEG {
		if img, ok := decodeScaledNative(data, 2*size); ok {
			return img, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// cropScaleSquare center-crops the largest square from src and scales it to
// exactly size×size (crop-to-fill, no distortion, no letterboxing).
//
// Large reductions run as a chain of 2× ApproxBiLinear halvings followed by a
// single CatmullRom pass for the final <4× step. A one-jump ApproxBiLinear from
// a 20+MP frame samples only a fraction of the source pixels and looks mushy;
// direct CatmullRom is sharp but ~250× slower. The chain is near-CatmullRom
// quality at close to ApproxBiLinear cost, since the expensive kernel only ever
// sees a ≤(4·size)² intermediate.
func cropScaleSquare(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, size, size))
	}
	side := min(sw, sh)
	x0 := b.Min.X + (sw-side)/2
	y0 := b.Min.Y + (sh-side)/2
	rect := image.Rect(x0, y0, x0+side, y0+side)

	for side >= 4*size {
		half := side / 2
		mid := image.NewRGBA(image.Rect(0, 0, half, half))
		xdraw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, rect, xdraw.Src, nil)
		src, rect, side = mid, mid.Bounds(), half
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, rect, xdraw.Over, nil)
	return dst
}

// Load returns a thumbnail for path, using (and populating) the JPEG disk
// cache under cacheDir. On any cache error it falls back to generating.
func Load(path string, size int, cacheDir string) (*image.RGBA, error) {
	key := cacheKey(path, size)
	cachePath := filepath.Join(cacheDir, key+".jpg")

	if img, err := readCache(cachePath); err == nil {
		return img, nil
	}

	img, err := Generate(path, size)
	if err != nil {
		return nil, err
	}
	if cacheDir != "" {
		_ = os.MkdirAll(cacheDir, 0o755)
		writeCache(cachePath, img)
	}
	return img, nil
}

// cacheKey derives a stable cache filename from path, modtime, size and the
// renderer version.
func cacheKey(path string, size int) string {
	var mod int64
	if info, err := os.Stat(path); err == nil {
		mod = info.ModTime().UnixNano()
	}
	h := sha256.Sum256([]byte(path + "|" + strconv.FormatInt(mod, 10) + "|" + strconv.Itoa(size) + "|" + cacheVersion))
	return hex.EncodeToString(h[:])
}

func readCache(cachePath string) (*image.RGBA, error) {
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	b := img.Bounds()
	rgba := image.NewRGBA(b)
	xdraw.Draw(rgba, b, img, b.Min, xdraw.Src)
	return rgba, nil
}

func writeCache(cachePath string, img *image.RGBA) {
	tmp := cachePath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: cacheQuality}); err != nil {
		f.Close()
		os.Remove(tmp)
		return
	}
	f.Close()
	_ = os.Rename(tmp, cachePath)
}

// CacheDir returns the per-user cache directory for rollus thumbnails.
func CacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "rollus", "thumbnails")
}
