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

func TestRenderOrbBrightCentreIsOpaque(t *testing.T) {
	// Head centre is at ~(0.54, 0.36) of the canvas.
	img := decode(t, RenderOrb(64, color.RGBA{R: 255, G: 190, B: 110, A: 255}, 1.0))
	_, _, _, a := img.At(35, 23).RGBA()
	if a < 0xf000 {
		t.Errorf("centre alpha = %d, want near-opaque", a>>8)
	}
}

func TestRenderOrbDimIsDarkerThanBright(t *testing.T) {
	warm := color.RGBA{R: 255, G: 190, B: 110, A: 255}
	bright := decode(t, RenderOrb(64, warm, 1.0))
	dim := decode(t, RenderOrb(64, warm, 0.15))
	if luminance(dim.At(35, 23)) >= luminance(bright.At(35, 23)) {
		t.Error("dim centre should be darker than bright centre")
	}
}

func TestRenderOrbCornerTransparent(t *testing.T) {
	img := decode(t, RenderOrb(64, color.RGBA{R: 255, G: 190, B: 110, A: 255}, 1.0))
	_, _, _, a := img.At(1, 1).RGBA()
	if a > 0x1000 {
		t.Errorf("corner alpha = %d, want near-transparent", a>>8)
	}
}
