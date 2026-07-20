package thumb

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateCropsToSquare(t *testing.T) {
	dir := t.TempDir()
	for name, dims := range map[string][2]int{
		"wide.png": {400, 200},
		"tall.png": {200, 400},
		"sq.png":   {300, 300},
	} {
		src := filepath.Join(dir, name)
		writePNG(t, src, dims[0], dims[1])
		img, err := Generate(src, 160)
		if err != nil {
			t.Fatalf("Generate(%s): %v", name, err)
		}
		b := img.Bounds()
		if b.Dx() != 160 || b.Dy() != 160 {
			t.Errorf("%s: thumbnail = %dx%d; want 160x160 (crop-to-fill)", name, b.Dx(), b.Dy())
		}
	}
}

func TestApplyOrientationRotates(t *testing.T) {
	// 2x1 image: red at (0,0), blue at (1,0).
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	red := color.RGBA{255, 0, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	src.Set(0, 0, red)
	src.Set(1, 0, blue)

	// Orientation 6 (rotate 90 CW): expect 1x2 with red on top.
	out := applyOrientation(src, 6)
	b := out.Bounds()
	if b.Dx() != 1 || b.Dy() != 2 {
		t.Fatalf("orientation 6 size = %dx%d; want 1x2", b.Dx(), b.Dy())
	}
	if got := out.At(0, 0); got != red {
		t.Errorf("orientation 6: top pixel = %v; want red", got)
	}
	if got := out.At(0, 1); got != blue {
		t.Errorf("orientation 6: bottom pixel = %v; want blue", got)
	}

	// Orientation 3 (rotate 180): expect blue then red.
	out = applyOrientation(src, 3)
	if got := out.At(0, 0); got != blue {
		t.Errorf("orientation 3: first pixel = %v; want blue", got)
	}
	// Orientation 1: unchanged instance.
	if applyOrientation(src, 1) != image.Image(src) {
		t.Error("orientation 1 should return src unchanged")
	}
}

func TestDecodeRawPreviewPicksSmallestAdequateJPEG(t *testing.T) {
	// Fabricate a "RAW" file: junk + small JPEG + junk + large JPEG + junk.
	small := encodeJPEG(t, 20, 20)
	large := encodeJPEG(t, 200, 100)
	var raw bytes.Buffer
	raw.Write([]byte("II*\x00fakeheader"))
	raw.Write(small)
	raw.Write([]byte{0, 1, 2, 3})
	raw.Write(large)
	raw.Write([]byte{4, 5, 6})

	path := filepath.Join(t.TempDir(), "test.nef")
	if err := os.WriteFile(path, raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// The 20x20 preview cannot cover a 64px thumb, so the 200x100 must win.
	img, err := decodeRawPreview(raw.Bytes(), 64)
	if err != nil {
		t.Fatalf("decodeRawPreview: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 100 {
		t.Fatalf("extracted preview = %dx%d; want the 200x100 (smallest adequate)", b.Dx(), b.Dy())
	}

	// A tiny target should prefer the cheap 20x20 preview over the large one.
	img, err = decodeRawPreview(raw.Bytes(), 16)
	if err != nil {
		t.Fatalf("decodeRawPreview(16): %v", err)
	}
	if b := img.Bounds(); b.Dx() != 20 || b.Dy() != 20 {
		t.Fatalf("extracted preview = %dx%d; want the 20x20 (smallest adequate)", b.Dx(), b.Dy())
	}

	// A target bigger than every preview falls back to the largest.
	img, err = decodeRawPreview(raw.Bytes(), 4096)
	if err != nil {
		t.Fatalf("decodeRawPreview(4096): %v", err)
	}
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 100 {
		t.Fatalf("extracted preview = %dx%d; want the 200x100 (largest fallback)", b.Dx(), b.Dy())
	}

	// End-to-end through Generate: raw ext must route through the extractor.
	th, err := Generate(path, 64)
	if err != nil {
		t.Fatalf("Generate raw: %v", err)
	}
	if b := th.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("raw thumbnail = %dx%d; want 64x64", b.Dx(), b.Dy())
	}
}

// TestRawPreviewImageTIFFRanged builds a minimal TIFF-based fake RAW whose IFD
// chain points at two embedded JPEGs and verifies the ranged reader finds and
// decodes the right one without a whole-file scan.
func TestRawPreviewImageTIFFRanged(t *testing.T) {
	small := encodeJPEG(t, 20, 20)
	medium := encodeJPEG(t, 300, 200)

	le := func(buf *bytes.Buffer, vals ...any) {
		for _, v := range vals {
			if err := binaryWrite(buf, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Header (8) + IFD0 (2+2*12+4=30) + IFD1 (30) = 68; JPEGs follow.
	offA := int64(68)
	offB := offA + int64(len(small))
	var raw bytes.Buffer
	le(&raw, [2]byte{'I', 'I'}, uint16(42), uint32(8))
	entry := func(tag uint16, val uint32) []any {
		return []any{tag, uint16(4) /*LONG*/, uint32(1), val}
	}
	le(&raw, uint16(2))
	le(&raw, entry(0x0201, uint32(offA))...)
	le(&raw, entry(0x0202, uint32(len(small)))...)
	le(&raw, uint32(8+30)) // next IFD
	le(&raw, uint16(2))
	le(&raw, entry(0x0201, uint32(offB))...)
	le(&raw, entry(0x0202, uint32(len(medium)))...)
	le(&raw, uint32(0))
	raw.Write(small)
	raw.Write(medium)

	path := filepath.Join(t.TempDir(), "ranged.nef")
	if err := os.WriteFile(path, raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	img, head, err := rawPreviewImage(path, 64)
	if err != nil {
		t.Fatalf("rawPreviewImage: %v", err)
	}
	if len(head) == 0 {
		t.Fatal("no head bytes returned")
	}
	// The 300x200 candidate must win over the 20x20 one. The native decoder is
	// allowed to hand back a pre-scaled frame, so check adequacy and aspect
	// rather than exact dimensions.
	b := img.Bounds()
	if min(b.Dx(), b.Dy()) < 64 || b.Dx() <= 20 || b.Dx() > 300 || b.Dx()*2 != b.Dy()*3 {
		t.Fatalf("preview = %dx%d; want a 3:2 frame from the 300x200 candidate", b.Dx(), b.Dy())
	}

	// The parser must have found both candidate ranges.
	if cands := parseTIFFPreviews(raw.Bytes()[:1024], int64(raw.Len())); len(cands) != 2 {
		t.Fatalf("parseTIFFPreviews found %d candidates; want 2", len(cands))
	}

	// End-to-end through Generate.
	th, err := Generate(path, 64)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if b := th.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("thumbnail = %dx%d; want 64x64", b.Dx(), b.Dy())
	}
}

func binaryWrite(buf *bytes.Buffer, v any) error {
	return binary.Write(buf, binary.LittleEndian, v)
}

// TestRawPreviewImageCR3 builds a minimal fake CR3 (ISO-BMFF) with a CMT1 EXIF
// block and a Canon preview uuid box and verifies the precise box parser finds
// the preview and the orientation.
func TestRawPreviewImageCR3(t *testing.T) {
	preview := encodeJPEG(t, 300, 200)

	box := func(typ string, payload []byte) []byte {
		var b bytes.Buffer
		if err := binary.Write(&b, binary.BigEndian, uint32(8+len(payload))); err != nil {
			t.Fatal(err)
		}
		b.WriteString(typ)
		b.Write(payload)
		return b.Bytes()
	}

	// CMT1 payload: TIFF EXIF with Orientation=6 (rotate 90 CW).
	var tiff bytes.Buffer
	le := func(vals ...any) {
		for _, v := range vals {
			if err := binaryWrite(&tiff, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	le([2]byte{'I', 'I'}, uint16(42), uint32(8))
	le(uint16(1))                                                  // one IFD entry
	le(uint16(0x0112), uint16(3), uint32(1), uint16(6), uint16(0)) // Orientation SHORT 6
	le(uint32(0))                                                  // no next IFD

	metaUUID := append(cr3MetaUUID[:], box("CMT1", tiff.Bytes())...)
	moov := box("moov", box("uuid", metaUUID))
	prvwUUID := append(cr3PreviewUUID[:], append(make([]byte, 24), preview...)...)
	prvw := box("uuid", prvwUUID)
	ftyp := box("ftyp", []byte("crx isom"))

	var raw bytes.Buffer
	raw.Write(ftyp)
	raw.Write(moov)
	raw.Write(prvw)
	raw.Write(box("mdat", bytes.Repeat([]byte{0xAB}, 4096)))

	path := filepath.Join(t.TempDir(), "fake.cr3")
	if err := os.WriteFile(path, raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	img, exif, err := rawPreviewImage(path, 64)
	if err != nil {
		t.Fatalf("rawPreviewImage: %v", err)
	}
	if b := img.Bounds(); min(b.Dx(), b.Dy()) < 64 {
		t.Fatalf("preview = %dx%d; too small", b.Dx(), b.Dy())
	}
	if len(exif) == 0 {
		t.Fatal("no EXIF blocks returned")
	}
	if o := readOrientation(exif[0]); o != 6 {
		t.Fatalf("orientation = %d; want 6 (from CMT1)", o)
	}

	// End-to-end: Generate must produce a square tile.
	th, err := Generate(path, 64)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if b := th.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("thumbnail = %dx%d; want 64x64", b.Dx(), b.Dy())
	}
}

// TestDecodeJPEGNativeMatchesPureGo verifies that the platform scaled decoder
// (WIC on Windows) produces a frame of the expected scale and with the same
// image content as the pure-Go decoder, within JPEG rounding tolerance.
func TestDecodeJPEGNativeMatchesPureGo(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("native decoder is Windows-only")
	}
	data := encodeJPEG(t, 1600, 1200)

	// short side 1200, target 320: one halving is allowed (600 >= 320), two are
	// not (300 < 320) -> expect the 1/2-scale 800x600 frame.
	img, ok := decodeScaledNative(data, 320)
	if !ok {
		t.Fatal("decodeScaledNative failed on a plain baseline JPEG")
	}
	b := img.Bounds()
	if b.Dx() != 800 || b.Dy() != 600 {
		t.Fatalf("scaled frame = %dx%d; want 800x600", b.Dx(), b.Dy())
	}

	// Content check: mean channel values must match the pure-Go decode.
	ref, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	nr, ng, nb := meanRGB(img)
	rr, rg, rb := meanRGB(ref)
	const tol = 4.0
	if abs(nr-rr) > tol || abs(ng-rg) > tol || abs(nb-rb) > tol {
		t.Fatalf("mean RGB native (%.1f %.1f %.1f) vs pure-Go (%.1f %.1f %.1f) diverge",
			nr, ng, nb, rr, rg, rb)
	}

	// A target bigger than the source must not upscale: full-size decode.
	img, ok = decodeScaledNative(data, 4096)
	if !ok {
		t.Fatal("decodeScaledNative failed at full size")
	}
	if b := img.Bounds(); b.Dx() != 1600 || b.Dy() != 1200 {
		t.Fatalf("full frame = %dx%d; want 1600x1200", b.Dx(), b.Dy())
	}
}

func meanRGB(img image.Image) (r, g, b float64) {
	bounds := img.Bounds()
	var n float64
	for y := bounds.Min.Y; y < bounds.Max.Y; y += 7 {
		for x := bounds.Min.X; x < bounds.Max.X; x += 7 {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			r += float64(cr >> 8)
			g += float64(cg >> 8)
			b += float64(cb >> 8)
			n++
		}
	}
	return r / n, g / n, b / n
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func encodeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 3), 90, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLoadUsesCache(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "img.png")
	writePNG(t, src, 100, 100)
	cache := filepath.Join(dir, "cache")

	if _, err := Load(src, 64, cache); err != nil {
		t.Fatalf("Load 1: %v", err)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries = %d, %v; want 1", len(entries), err)
	}
	if _, err := Load(src, 64, cache); err != nil {
		t.Fatalf("Load 2 (cached): %v", err)
	}
	entries, _ = os.ReadDir(cache)
	if len(entries) != 1 {
		t.Fatalf("cache entries after re-load = %d; want 1 (no duplicate)", len(entries))
	}
}

func TestGenerateRejectsNonImage(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "not.png")
	os.WriteFile(bad, []byte("not an image"), 0o644)
	if _, err := Generate(bad, 64); err == nil {
		t.Fatal("expected error decoding non-image")
	}
}
