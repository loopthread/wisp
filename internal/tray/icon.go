// Package tray renders the Wisp tray icon: a glowing orb with a
// tapering tail, tinted by the state of the default room.
package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// RenderOrb renders the wisp at the given pixel size. glow is the orb
// colour; brightness (0..1) scales luminance/alpha so the same shape
// can serve on (bright), dim and off (pale, low brightness) states.
// The disconnected "flicker" is produced by the caller swapping
// between two brightnesses over time.
func RenderOrb(size int, glow color.RGBA, brightness float64) []byte {
	if size <= 0 {
		size = 64
	}
	if brightness < 0 {
		brightness = 0
	}
	if brightness > 1 {
		brightness = 1
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	cx, cy, r := 0.54*s, 0.36*s, 0.23*s // head centre/radius
	aa := 0.045 * s                     // anti-aliasing band

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5

			// Head: circle.
			dHead := math.Hypot(fx-cx, fy-cy) - r

			// Tail: tapering shape below the head, drifting left
			// and narrowing to a point.
			dTail := math.Inf(1)
			if fy > cy {
				t := (fy - cy) / (0.94*s - cy)
				if t <= 1 {
					tailCx := cx - t*0.26*s
					halfW := r * math.Pow(1-t, 1.25) * 0.8
					dTail = math.Abs(fx-tailCx) - halfW
				}
			}
			d := math.Min(dHead, dTail)

			// Solid body with anti-aliased edge.
			body := clamp01(0.5 - d/aa)
			// Soft outer glow.
			sigma := 0.16 * s
			glowA := math.Exp(-(d * d) / (2 * sigma * sigma))
			if d < 0 {
				glowA = 1
			}
			alpha := math.Max(body, glowA*0.38)
			if alpha <= 0 {
				continue
			}

			// Core leans white near the head centre.
			coreMix := clamp01(-dHead / (r * 0.9))
			cr := lerp(float64(glow.R), 255, coreMix*0.55)
			cg := lerp(float64(glow.G), 255, coreMix*0.55)
			cb := lerp(float64(glow.B), 255, coreMix*0.55)

			lum := 0.30 + 0.70*brightness
			a := alpha * (0.35 + 0.65*brightness)
			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(cr * lum),
				G: clampByte(cg * lum),
				B: clampByte(cb * lum),
				A: clampByte(a * 255),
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

func lerp(a, b, t float64) float64 { return a + (b-a)*t }
