package thumb

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

// rawExts lists camera RAW extensions the gallery understands. Their pixel data
// is proprietary, but virtually every RAW file embeds one or more full JPEG
// previews; we extract and decode the largest of them. This is format-agnostic,
// so it covers TIFF-based formats (CR2, NEF, ARW, DNG, ORF, RW2, PEF, SRW, …)
// as well as container formats like CR3 and RAF.
var rawExts = map[string]struct{}{
	"cr2": {}, "cr3": {}, "crw": {}, // Canon
	"nef": {}, "nrw": {}, // Nikon
	"arw": {}, "srf": {}, "sr2": {}, // Sony
	"dng": {}, "orf": {}, "rw2": {}, "raf": {}, // Adobe, Olympus, Panasonic, Fuji
	"pef": {}, "ptx": {}, "srw": {}, "x3f": {}, // Pentax, Samsung, Sigma
	"3fr": {}, "fff": {}, // Hasselblad
	"erf": {}, "kdc": {}, "dcr": {}, "k25": {}, "mdc": {}, // Epson, Kodak, Minolta
	"mos": {}, "cap": {}, "iiq": {}, // Leaf, Phase One
	"mrw": {}, "mef": {}, "rwl": {}, "gpr": {}, // Minolta, Mamiya, Leica, GoPro
	"raw": {}, // generic (Panasonic/Leica)
}

func isRawExt(ext string) bool {
	_, ok := rawExts[ext]
	return ok
}

// IsRawExt reports whether ext (lowercase, no dot) is a known RAW extension.
func IsRawExt(ext string) bool { return isRawExt(ext) }

var errNoPreview = errors.New("thumb: no embedded JPEG preview found")

var jpegSOI = []byte{0xFF, 0xD8, 0xFF}

// pickPreviewOffset scans data for embedded JPEG streams and returns the start
// offset of the cheapest one that is still big enough for a size×size
// thumbnail: the smallest preview whose short side is at least size, else the
// largest available. Returns -1 when nothing decodable is found.
//
// DecodeConfig probes are bounded to the first 128KB after each candidate:
// 0xFFD8FF appears routinely inside compressed sensor data, and an unbounded
// probe on such a false match can wander through megabytes of garbage (the
// worst CR2s spent ~8s per file on this).
func pickPreviewOffset(data []byte, size int) int {
	const maxCandidates = 32
	const probeLimit = 128 << 10
	var starts []int
	for off := 0; len(starts) < maxCandidates; {
		i := bytes.Index(data[off:], jpegSOI)
		if i < 0 {
			break
		}
		starts = append(starts, off+i)
		off += i + 3
	}

	best, bestArea := -1, 0   // largest overall (fallback)
	fit, fitArea := -1, 1<<62 // smallest that is still ≥ size
	for _, s := range starts {
		probe := data[s:min(s+probeLimit, len(data))]
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(probe))
		if err != nil {
			continue
		}
		area := cfg.Width * cfg.Height
		if area > bestArea {
			bestArea = area
			best = s
		}
		if min(cfg.Width, cfg.Height) >= size && area < fitArea {
			fitArea = area
			fit = s
		}
	}
	if fit >= 0 {
		return fit
	}
	return best
}

// decodeRawPreview finds embedded JPEG streams inside RAW file bytes and
// decodes the cheapest one that is still big enough for a size×size thumbnail.
// RAW files typically embed a tiny thumbnail, a medium preview and a
// full-resolution one; decoding the full-res preview just to downscale it to a
// thumbnail wastes enormous amounts of memory, which crashed the app when many
// decode workers ran at once.
//
// This is the full-buffer fallback; the ranged reader in rawfile.go avoids
// loading whole RAW files in the first place.
func decodeRawPreview(data []byte, size int) (image.Image, error) {
	best := pickPreviewOffset(data, size)
	if best < 0 {
		return nil, errNoPreview
	}
	return decodeJPEG(data[best:], size)
}
