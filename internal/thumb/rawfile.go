package thumb

// Ranged RAW preview reading. RAW files are 20-30MB, but the embedded JPEG
// preview worth decoding is typically 0.5-2MB; on a large library, whole-file
// reads made the cold thumbnail pass disk-bound. TIFF-based formats (CR2, NEF,
// ARW, DNG, ORF, …) expose exact preview ranges in their IFD chain, so only the
// chosen range is read. Container formats (CR3, RAF, …) keep their previews
// near the start of the file and are scanned within a bounded head window.
// Generate falls back to the whole-file scan when neither works.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
)

const (
	rawHeadTIFF = 256 << 10 // IFD chains live at the front of the file
	rawHeadScan = 8 << 20   // container formats: previews sit near the start
	probeBytes  = 64 << 10  // enough JPEG header to reach SOF in any preview
)

// rawPreviewImage decodes the best embedded preview of the RAW file at path
// while reading as little of the file as possible. It returns the decoded
// frame plus one or more TIFF-format EXIF blocks: the first is used for
// orientation, all of them for viewer metadata (CR3 splits its EXIF between
// CMT1 and CMT2 boxes).
func rawPreviewImage(path string, size int) (image.Image, [][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	fileSize := st.Size()

	head := make([]byte, min(rawHeadTIFF, fileSize))
	if _, err := f.ReadAt(head, 0); err != nil {
		return nil, nil, err
	}

	// TIFF-based RAW: exact preview ranges from the IFD chain.
	if img, err := decodeTIFFPreview(f, head, fileSize, size); err == nil {
		return img, [][]byte{head}, nil
	}

	// CR3 / ISO-BMFF: precise box walk — read just the preview payload, and
	// take EXIF from the CMT1/CMT2 blocks (TIFF blobs the generic EXIF reader
	// can parse, unlike the CR3 container itself).
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		if info, ok := parseCR3(f, fileSize); ok {
			buf := make([]byte, min(info.prvwLen, rawHeadScan))
			if _, err := f.ReadAt(buf, info.prvwOff); err == nil {
				if off := pickPreviewOffset(buf, size); off >= 0 {
					if img, err := decodeJPEG(buf[off:], size); err == nil {
						exif := [][]byte{head}
						if b := readRange(f, info.cmt1Off, info.cmt1Len); b != nil {
							exif = [][]byte{b}
						}
						if b := readRange(f, info.cmt2Off, info.cmt2Len); b != nil {
							exif = append(exif, b)
						}
						return img, exif, nil
					}
				}
			}
		}
	}

	// Other container RAW: scan a bounded head window for JPEG streams.
	scan := make([]byte, min(rawHeadScan, fileSize))
	if _, err := f.ReadAt(scan, 0); err != nil {
		return nil, nil, err
	}
	if off := pickPreviewOffset(scan, size); off >= 0 {
		if img, err := decodeJPEG(scan[off:], size); err == nil {
			return img, [][]byte{head}, nil
		}
	}
	return nil, nil, errNoPreview
}

// readRange reads a small byte range; nil when absent, oversized or failed.
func readRange(f *os.File, off, size int64) []byte {
	if off <= 0 || size <= 0 || size > 4<<20 {
		return nil
	}
	buf := make([]byte, size)
	if _, err := f.ReadAt(buf, off); err != nil {
		return nil
	}
	return buf
}

// tiffPreview is one candidate byte range parsed from an IFD.
type tiffPreview struct {
	off, size int64
}

// decodeTIFFPreview parses the TIFF IFD chain in head, probes each candidate
// preview range, reads only the chosen one and decodes it.
func decodeTIFFPreview(f *os.File, head []byte, fileSize int64, size int) (image.Image, error) {
	cands := parseTIFFPreviews(head, fileSize)
	if len(cands) == 0 {
		return nil, errNoPreview
	}

	// Probe each candidate's JPEG header for its dimensions (this also filters
	// non-decodable ranges such as CR2's lossless-JPEG sensor data). Selection
	// mirrors pickPreviewOffset: smallest adequate, else largest.
	best, bestArea := -1, 0
	fit, fitArea := -1, 1<<62
	probe := make([]byte, probeBytes)
	for i, c := range cands {
		n, _ := f.ReadAt(probe[:min(int64(probeBytes), c.size)], c.off)
		if n == 0 || !bytes.HasPrefix(probe[:n], jpegSOI) {
			continue
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(probe[:n]))
		if err != nil {
			continue
		}
		area := cfg.Width * cfg.Height
		if area > bestArea {
			bestArea = area
			best = i
		}
		if min(cfg.Width, cfg.Height) >= size && area < fitArea {
			fitArea = area
			fit = i
		}
	}
	if fit >= 0 {
		best = fit
	}
	if best < 0 {
		return nil, errNoPreview
	}

	c := cands[best]
	buf := make([]byte, c.size)
	if _, err := f.ReadAt(buf, c.off); err != nil {
		return nil, err
	}
	return decodeJPEG(buf, size)
}

// parseTIFFPreviews walks the TIFF IFD chain (including SubIFDs) in head and
// collects candidate embedded-JPEG byte ranges: JPEGInterchangeFormat/-Length
// pairs and single-strip old-JPEG images. Candidate ranges are validated
// against the file size; anything the parser cannot see inside head is simply
// skipped — the caller has fallbacks.
func parseTIFFPreviews(head []byte, fileSize int64) []tiffPreview {
	if len(head) < 8 {
		return nil
	}
	var bo binary.ByteOrder
	switch {
	case head[0] == 'I' && head[1] == 'I':
		bo = binary.LittleEndian
	case head[0] == 'M' && head[1] == 'M':
		bo = binary.BigEndian
	default:
		return nil
	}

	var out []tiffPreview
	visited := map[int64]bool{}
	var walk func(off int64, depth int)
	walk = func(off int64, depth int) {
		if depth > 8 || off < 8 || off+2 > int64(len(head)) || visited[off] {
			return
		}
		visited[off] = true
		n := int64(bo.Uint16(head[off:]))
		if n == 0 || n > 512 || off+2+n*12+4 > int64(len(head)) {
			return
		}
		var jpegOff, jpegLen, stripOff, stripLen, compression int64
		for i := range n {
			e := off + 2 + i*12
			tag := bo.Uint16(head[e:])
			typ := bo.Uint16(head[e+2:])
			cnt := bo.Uint32(head[e+4:])
			val := int64(bo.Uint32(head[e+8:]))
			if typ == 3 && cnt == 1 { // SHORT: value packed in the first 2 bytes
				val = int64(bo.Uint16(head[e+8:]))
			}
			switch tag {
			case 0x0103: // Compression
				compression = val
			case 0x0111: // StripOffsets
				if cnt == 1 {
					stripOff = val
				}
			case 0x0117: // StripByteCounts
				if cnt == 1 {
					stripLen = val
				}
			case 0x0201: // JPEGInterchangeFormat
				jpegOff = val
			case 0x0202: // JPEGInterchangeFormatLength
				jpegLen = val
			case 0x014a: // SubIFDs
				if cnt == 1 {
					walk(val, depth+1)
				} else {
					for j := int64(0); j < int64(cnt) && j < 8; j++ {
						p := val + 4*j
						if p+4 <= int64(len(head)) {
							walk(int64(bo.Uint32(head[p:])), depth+1)
						}
					}
				}
			}
		}
		add := func(o, l int64) {
			if o > 0 && l > 512 && o+l <= fileSize {
				out = append(out, tiffPreview{o, l})
			}
		}
		if jpegOff > 0 && jpegLen > 0 {
			add(jpegOff, jpegLen)
		}
		// Old-JPEG (6) or JPEG (7) compressed single-strip images; the probe
		// step filters out non-decodable variants (e.g. lossless sensor data).
		if stripOff > 0 && stripLen > 0 && (compression == 6 || compression == 7) {
			add(stripOff, stripLen)
		}
		walk(int64(bo.Uint32(head[off+2+n*12:])), depth+1) // next IFD
	}
	walk(int64(bo.Uint32(head[4:8])), 0)
	return out
}
