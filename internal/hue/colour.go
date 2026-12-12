package hue

import (
	"image/color"
	"math"
)

// --- Kelvin <-> mirek -------------------------------------------------

func KelvinToMirek(k int) int {
	if k <= 0 {
		return 0
	}
	return int(math.Round(1e6 / float64(k)))
}

func MirekToKelvin(mirek int) int {
	if mirek <= 0 {
		return 0
	}
	return int(math.Round(1e6 / float64(mirek)))
}

// KelvinApproxRGB approximates a blackbody colour (Tanner Helland).
func KelvinApproxRGB(kelvin int) color.RGBA {
	t := float64(kelvin) / 100
	red := kelvinToChannel(t, 0, 1.0)
	green := kelvinToChannel(t, 1, 0.96)
	blue := kelvinToChannel(t, 2, 0.94)
	return color.RGBA{R: red, G: green, B: blue, A: 255}
}

func kelvinToChannel(t float64, ch int, factor float64) uint8 {
	var v float64
	switch ch {
	case 0: // red
		if t <= 66 {
			v = 1
		} else {
			v = 1.2929 * math.Pow(t-60, -0.1332) * factor
		}
	case 1: // green
		if t <= 66 {
			v = (0.39008*math.Log(t) - 0.63184) * factor
		} else {
			v = 1.12989 * math.Pow(t-60, -0.0755) * factor
		}
	default: // blue
		if t >= 66 {
			v = 1
		} else if t <= 19 {
			v = 0
		} else {
			v = (0.54320679*math.Log(t-10) - 1.196254) * factor
		}
	}
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	return uint8(math.Round(v * 255))
}

// --- Gamuts -----------------------------------------------------------

type xyPoint struct{ X, Y float64 }

// Philips Hue gamut triangles (xy corners), per documentation.
var gamuts = map[string][3]xyPoint{
	"A": {{0.704, 0.296}, {0.215, 0.710}, {0.138, 0.040}},
	"B": {{0.675, 0.322}, {0.409, 0.518}, {0.167, 0.040}},
	"C": {{0.6915, 0.3083}, {0.2303, 0.7543}, {0.1532, 0.0480}},
}

func gamutTriangle(gamut string) [3]xyPoint {
	if g, ok := gamuts[gamut]; ok {
		return g
	}
	return gamuts["C"]
}

// ClampToGamut returns the closest point inside the gamut triangle.
func ClampToGamut(x, y float64, gamut string) (float64, float64) {
	tri := gamutTriangle(gamut)
	p := xyPoint{x, y}
	if pointInTriangle(p, tri) {
		return x, y
	}
	best := tri[0]
	bestD := math.Inf(1)
	for i := 0; i < 3; i++ {
		q := closestOnSegment(p, tri[i], tri[(i+1)%3])
		d := (p.X-q.X)*(p.X-q.X) + (p.Y-q.Y)*(p.Y-q.Y)
		if d < bestD {
			bestD, best = d, q
		}
	}
	return best.X, best.Y
}

func pointInTriangle(p xyPoint, t [3]xyPoint) bool {
	sign := func(a, b, c xyPoint) float64 {
		return (a.X-c.X)*(b.Y-c.Y) - (b.X-c.X)*(a.Y-c.Y)
	}
	d1 := sign(p, t[0], t[1])
	d2 := sign(p, t[1], t[2])
	d3 := sign(p, t[2], t[0])
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func closestOnSegment(p, a, b xyPoint) xyPoint {
	dx, dy := b.X-a.X, b.Y-a.Y
	lengthSq := dx*dx + dy*dy
	if lengthSq == 0 {
		return a
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lengthSq
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return xyPoint{a.X + t*dx, a.Y + t*dy}
}

// --- sRGB <-> xy ------------------------------------------------------

// RGBToXY converts an sRGB colour to CIE xy, clamped into the gamut.
func RGBToXY(r, g, b uint8, gamut string) (float64, float64) {
	lin := func(c uint8) float64 {
		v := float64(c) / 255
		if v > 0.04045 {
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return v / 12.92
	}
	rL, gL, bL := lin(r), lin(g), lin(b)
	x := rL*0.4124 + gL*0.3576 + bL*0.1805
	y := rL*0.2126 + gL*0.7152 + bL*0.0722
	z := rL*0.0193 + gL*0.1192 + bL*0.9505
	sum := x + y + z
	if sum == 0 {
		return 0.3127, 0.3290 // D65 fallback
	}
	return ClampToGamut(x/sum, y/sum, gamut)
}

// XYToRGB converts CIE xy (with Y=1) in the given gamut to sRGB.
func XYToRGB(x, y float64, gamut string) color.RGBA {
	x, y = ClampToGamut(x, y, gamut)
	if y == 0 {
		y = 0.0001
	}
	// XYZ with Y=1.
	X := x / y
	Y := 1.0
	Z := (1 - x - y) / y
	r := X*3.2406 + Y*-1.5372 + Z*-0.4986
	g := X*-0.9689 + Y*1.8758 + Z*0.0415
	b := X*0.0557 + Y*-0.2040 + Z*1.0570
	enc := func(c float64) uint8 {
		if c <= 0.0031308 {
			c *= 12.92
		} else {
			c = 1.055*math.Pow(c, 1/2.4) - 0.055
		}
		if c < 0 {
			c = 0
		}
		if c > 1 {
			c = 1
		}
		return uint8(math.Round(c * 255))
	}
	return color.RGBA{R: enc(r), G: enc(g), B: enc(b), A: 255}
}

// --- Averaging for the tray icon --------------------------------------

// AverageLights averages the on-lights into one colour + brightness
// (0..1). Colour lights contribute their xy colour (gamut-clamped),
// temp lights an approximated blackbody colour, on/off-only lights a
// neutral warm white. anyOn is false when every light is off.
func AverageLights(lights []Light) (col color.RGBA, brightness float64, anyOn bool) {
	var rSum, gSum, bSum, briSum, n float64
	for _, l := range lights {
		if !l.On.On {
			continue
		}
		var c color.RGBA
		switch {
		case l.Color != nil:
			c = XYToRGB(l.Color.XY.X, l.Color.XY.Y, l.Color.GamutType)
		case l.ColorTemperature != nil && l.ColorTemperature.Mirek > 0:
			c = KelvinApproxRGB(MirekToKelvin(l.ColorTemperature.Mirek))
		default:
			// A light that reports mirek 0 has no usable temperature yet;
			// fall back to the neutral warm white rather than 0 K red.
			c = color.RGBA{R: 255, G: 214, B: 170, A: 255}
		}
		bri := 1.0
		if l.Dimming != nil {
			bri = l.Dimming.Brightness / 100
		}
		rSum += float64(c.R)
		gSum += float64(c.G)
		bSum += float64(c.B)
		briSum += bri
		n++
	}
	if n == 0 {
		return color.RGBA{R: 150, G: 155, B: 165, A: 255}, 0, false
	}
	return color.RGBA{
		R: uint8(rSum / n),
		G: uint8(gSum / n),
		B: uint8(bSum / n),
		A: 255,
	}, briSum / n, true
}
