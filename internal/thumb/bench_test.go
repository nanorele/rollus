package thumb

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// benchSource writes a photo-sized JPEG (4000×3000) once per benchmark run.
func benchSource(b *testing.B) string {
	b.Helper()
	path := filepath.Join(b.TempDir(), "photo.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	for y := 0; y < 3000; y += 3 {
		for x := 0; x < 4000; x += 3 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		b.Fatal(err)
	}
	f.Close()
	return path
}

// BenchmarkGenerate measures the full cold path: read + decode + orient + scale
// (uses the native scaled decoder where available).
func BenchmarkGenerate(b *testing.B) {
	path := benchSource(b)
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(path, 160); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkGeneratePureGo is the same cold path with the native decoder off,
// for before/after comparison.
func BenchmarkGeneratePureGo(b *testing.B) {
	path := benchSource(b)
	disableNativeJPEG = true
	defer func() { disableNativeJPEG = false }()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Generate(path, 160); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkColdBatch measures aggregate cold throughput: a pool of K workers
// generating thumbnails for a batch of photo-sized JPEGs (the gallery's
// first-pass scenario). ns/op is the whole batch; divide by batchN for
// per-photo cost.
func BenchmarkColdBatch(b *testing.B) {
	const batchN = 32
	paths := make([]string, 4)
	for i := range paths {
		paths[i] = benchSource(b)
	}
	for _, workers := range []int{4, 6, 8, 12, 15} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			for b.Loop() {
				var wg sync.WaitGroup
				jobs := make(chan string, batchN)
				for range batchN {
					jobs <- paths[len(jobs)%len(paths)]
				}
				close(jobs)
				for range workers {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for p := range jobs {
							if _, err := Generate(p, 256); err != nil {
								b.Error(err)
								return
							}
						}
					}()
				}
				wg.Wait()
			}
		})
	}
}

// BenchmarkLoadCached measures the warm path: thumbnail served from disk cache.
func BenchmarkLoadCached(b *testing.B) {
	path := benchSource(b)
	cache := filepath.Join(b.TempDir(), "cache")
	if _, err := Load(path, 160, cache); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := Load(path, 160, cache); err != nil {
			b.Fatal(err)
		}
	}
}

// Scaler comparison on a decoded 4000×3000 source.
func benchScale(b *testing.B, scaler xdraw.Scaler) {
	src := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	dst := image.NewRGBA(image.Rect(0, 0, 160, 160))
	b.ResetTimer()
	for b.Loop() {
		scaler.Scale(dst, dst.Bounds(), src, image.Rect(500, 0, 3500, 3000), xdraw.Over, nil)
	}
}

func BenchmarkScaleApproxBiLinear(b *testing.B) { benchScale(b, xdraw.ApproxBiLinear) }
func BenchmarkScaleCatmullRom(b *testing.B)     { benchScale(b, xdraw.CatmullRom) }

// Cache format comparison: decode a 160×160 thumbnail from JPEG vs PNG bytes.
func benchCacheDecode(b *testing.B, encode func(*image.RGBA) []byte, decode func([]byte) error) {
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := range 160 {
		for x := range 160 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	data := encode(img)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		if err := decode(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCacheDecodeJPEG(b *testing.B) {
	benchCacheDecode(b,
		func(img *image.RGBA) []byte {
			var buf bytes.Buffer
			jpeg.Encode(&buf, img, &jpeg.Options{Quality: cacheQuality})
			return buf.Bytes()
		},
		func(data []byte) error {
			_, err := jpeg.Decode(bytes.NewReader(data))
			return err
		})
}

func BenchmarkCacheDecodePNG(b *testing.B) {
	benchCacheDecode(b,
		func(img *image.RGBA) []byte {
			var buf bytes.Buffer
			png.Encode(&buf, img)
			return buf.Bytes()
		},
		func(data []byte) error {
			_, err := png.Decode(bytes.NewReader(data))
			return err
		})
}
