package thumb

// Precise CR3 (Canon RAW 3, ISO-BMFF) parsing. Instead of scanning a multi-MB
// head window for JPEG signatures, the box tree is walked with a handful of
// tiny header reads: the Canon preview uuid box yields the exact preview
// payload range, and the CMT1 box inside moov holds a TIFF-format EXIF block
// (CR3 orientation is unreadable by the generic EXIF path, which expects the
// file itself to be TIFF or JPEG).

import (
	"encoding/binary"
	"os"
)

var (
	// Top-level uuid box holding the PRVW preview JPEG.
	cr3PreviewUUID = [16]byte{0xea, 0xf4, 0x2b, 0x5e, 0x1c, 0x98, 0x4b, 0x88, 0xb9, 0xfb, 0xb7, 0xdc, 0x40, 0x6e, 0x4d, 0x16}
	// moov-level uuid box holding Canon metadata boxes (CMT1..CMT4, THMB, …).
	cr3MetaUUID = [16]byte{0x85, 0xc0, 0xb6, 0x87, 0x82, 0x0f, 0x11, 0xe0, 0x81, 0x11, 0xf4, 0xce, 0x46, 0x2b, 0x6a, 0x48}
)

// cr3Info holds byte ranges located in the CR3 box tree.
type cr3Info struct {
	prvwOff, prvwLen int64 // preview uuid payload (contains the PRVW JPEG)
	cmt1Off, cmt1Len int64 // CMT1 payload: TIFF-format EXIF IFD0
	cmt2Off, cmt2Len int64 // CMT2 payload: TIFF-format Exif IFD (exposure etc.)
}

// parseCR3 walks the ISO-BMFF box tree reading only box headers and returns
// the ranges of the preview payload and the CMT1 EXIF block.
func parseCR3(f *os.File, fileSize int64) (cr3Info, bool) {
	var info cr3Info
	var walk func(start, end int64, depth int)
	walk = func(start, end int64, depth int) {
		if depth > 4 {
			return
		}
		pos := start
		for n := 0; pos+8 <= end && n < 64; n++ {
			var hdr [8]byte
			if _, err := f.ReadAt(hdr[:], pos); err != nil {
				return
			}
			boxSize := int64(binary.BigEndian.Uint32(hdr[0:4]))
			typ := string(hdr[4:8])
			payload := pos + 8
			switch boxSize {
			case 0: // box extends to the end of the enclosing container
				boxSize = end - pos
			case 1: // 64-bit size follows the header
				var ext [8]byte
				if _, err := f.ReadAt(ext[:], pos+8); err != nil {
					return
				}
				boxSize = int64(binary.BigEndian.Uint64(ext[:]))
				payload = pos + 16
			}
			if boxSize < payload-pos || pos+boxSize > end {
				return // malformed
			}
			boxEnd := pos + boxSize
			switch typ {
			case "uuid":
				var uuid [16]byte
				if _, err := f.ReadAt(uuid[:], payload); err != nil {
					return
				}
				switch uuid {
				case cr3PreviewUUID:
					info.prvwOff, info.prvwLen = payload+16, boxEnd-(payload+16)
				case cr3MetaUUID:
					walk(payload+16, boxEnd, depth+1)
				}
			case "moov":
				walk(payload, boxEnd, depth+1)
			case "CMT1":
				info.cmt1Off, info.cmt1Len = payload, boxEnd-payload
			case "CMT2":
				info.cmt2Off, info.cmt2Len = payload, boxEnd-payload
			}
			pos = boxEnd
		}
	}
	walk(0, fileSize, 0)
	return info, info.prvwLen > 0
}
