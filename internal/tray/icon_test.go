package tray

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

func decode(t *testing.T, data []byte) interface {
	At(x, y int) color.Color
} {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	return img
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return float64(uint8(r>>8)) + float64(uint8(g>>8)) + float64(uint8(b>>8))
}

func TestRenderMarkBulbCentreIsOpaque(t *testing.T) {
	// The bulb centre sits at roughly (0.5, 0.78) of the canvas.
	img := decode(t, RenderMark(64, color.RGBA{R: 95, G: 210, B: 251, A: 255}, 1.0))
	_, _, _, a := img.At(32, 50).RGBA()
	if a < 0xf000 {
		t.Errorf("centre alpha = %d, want near-opaque", a>>8)
	}
}

func TestRenderMarkDimIsDarkerThanBright(t *testing.T) {
	glow := color.RGBA{R: 95, G: 210, B: 251, A: 255}
	bright := decode(t, RenderMark(64, glow, 1.0))
	dim := decode(t, RenderMark(64, glow, 0.15))
	if luminance(dim.At(32, 50)) >= luminance(bright.At(32, 50)) {
		t.Error("dim centre should be darker than bright centre")
	}
}

func TestRenderMarkCornerTransparent(t *testing.T) {
	img := decode(t, RenderMark(64, color.RGBA{R: 95, G: 210, B: 251, A: 255}, 1.0))
	_, _, _, a := img.At(1, 1).RGBA()
	if a > 0x1000 {
		t.Errorf("corner alpha = %d, want near-transparent", a>>8)
	}
}
