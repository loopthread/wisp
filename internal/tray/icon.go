// Package tray renders the Wisp tray mark: the monochrome Wisp glyph
// tinted by the state of the default room.
package tray

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

// wisp-mono.png is rasterised from icons/icon-mono.svg.
//
//go:embed wisp-mono.png
var wispMonoPNG []byte

var (
	monoOnce sync.Once
	monoMark image.Image
)

func monoImage() image.Image {
	monoOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(wispMonoPNG))
		if err != nil {
			// The embedded asset is generated from the icon source; a
			// decode failure means the binary is corrupt.
			panic(err)
		}
		monoMark = img
	})
	return monoMark
}

// RenderMark renders the Wisp mark at the given pixel size. glow is the
// mark colour; brightness (0..1) scales luminance/alpha so the same shape
// can serve on (bright), dim and off (pale, low brightness) states.
// The disconnected "flicker" is produced by the caller swapping
// between two brightnesses over time.
func RenderMark(size int, glow color.RGBA, brightness float64) []byte {
	if size <= 0 {
		size = 64
	}
	brightness = clamp01(brightness)
	src := monoImage()

	bounds := src.Bounds()
	scaleX := float64(bounds.Dx()) / float64(size)
	scaleY := float64(bounds.Dy()) / float64(size)

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	lum := 0.30 + 0.70*brightness
	r := float64(glow.R) * lum
	g := float64(glow.G) * lum
	b := float64(glow.B) * lum
	alphaScale := 0.35 + 0.65*brightness

	for y := 0; y < size; y++ {
		y0 := float64(y) * scaleY
		for x := 0; x < size; x++ {
			x0 := float64(x) * scaleX
			a := averageAlpha(src, x0, y0, x0+scaleX, y0+scaleY)
			if a <= 0 {
				continue
			}
			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(r),
				G: clampByte(g),
				B: clampByte(b),
				A: clampByte(a * alphaScale * 255),
			})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		// Encoding to an in-memory buffer cannot realistically fail.
		panic(err)
	}
	return buf.Bytes()
}

// averageAlpha returns the mean alpha of src over the given source
// rectangle, sampled on a small grid so downscaled edges stay smooth.
func averageAlpha(src image.Image, x0, y0, x1, y1 float64) float64 {
	const samples = 4
	var sum float64
	dx := (x1 - x0) / samples
	dy := (y1 - y0) / samples
	for j := 0; j < samples; j++ {
		sy := int(math.Floor(y0 + (float64(j)+0.5)*dy))
		for i := 0; i < samples; i++ {
			sx := int(math.Floor(x0 + (float64(i)+0.5)*dx))
			_, _, _, a := src.At(sx, sy).RGBA()
			sum += float64(a) / 0xffff
		}
	}
	return sum / (samples * samples)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v + 0.5)
}
