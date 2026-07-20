// Command genimg writes a handful of test images for gallery testing.
package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
)

func main() {
	dir := os.Args[1]
	_ = os.MkdirAll(dir, 0o755)
	palette := []color.RGBA{
		{220, 80, 80, 255}, {80, 180, 120, 255}, {80, 120, 220, 255},
		{230, 190, 60, 255}, {160, 90, 200, 255}, {60, 200, 200, 255},
	}
	for i, c := range palette {
		img := image.NewRGBA(image.Rect(0, 0, 320, 240))
		for y := 0; y < 240; y++ {
			for x := 0; x < 320; x++ {
				img.Set(x, y, color.RGBA{c.R - uint8(x/4), c.G, c.B, 255})
			}
		}
		if i%2 == 0 {
			f, _ := os.Create(filepath.Join(dir, "img"+string(rune('A'+i))+".png"))
			_ = png.Encode(f, img)
			f.Close()
		} else {
			f, _ := os.Create(filepath.Join(dir, "img"+string(rune('A'+i))+".jpg"))
			_ = jpeg.Encode(f, img, &jpeg.Options{Quality: 90})
			f.Close()
		}
	}
}
