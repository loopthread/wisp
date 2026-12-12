package hue

import (
	"image/color"
	"math"
	"testing"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestKelvinMirekRoundTrip(t *testing.T) {
	for _, k := range []int{2200, 2700, 4000, 6500} {
		if got := MirekToKelvin(KelvinToMirek(k)); !near(float64(got), float64(k), 10) {
			t.Errorf("kelvin %d -> mirek -> %d", k, got)
		}
	}
	if KelvinToMirek(2700) != 370 {
		t.Errorf("2700K = %d mirek, want 370", KelvinToMirek(2700))
	}
}

func TestRGBToXYKnownVectors(t *testing.T) {
	// sRGB pure red (D65, wide gamut "C" leaves it near the edge).
	x, y := RGBToXY(255, 0, 0, "")
	if !near(x, 0.64, 0.03) || !near(y, 0.33, 0.03) {
		t.Errorf("red xy = %.3f, %.3f; want ~0.64, 0.33", x, y)
	}
	// D65 white.
	x, y = RGBToXY(255, 255, 255, "")
	if !near(x, 0.3127, 0.01) || !near(y, 0.3290, 0.01) {
		t.Errorf("white xy = %.3f, %.3f; want ~0.3127, 0.3290", x, y)
	}
}

func TestXYToRGBRoundTripRed(t *testing.T) {
	x, y := RGBToXY(255, 0, 0, "C")
	c := XYToRGB(x, y, "C")
	if c.R < 200 || c.G > 90 || c.B > 90 {
		t.Errorf("round-trip red = %+v, want strongly red", c)
	}
}

func TestClampToGamutPullsOutsidePointsIn(t *testing.T) {
	// Saturated blue xy is outside gamut C; clamped point must be inside.
	x, y := ClampToGamut(0.05, 0.02, "C")
	cx, cy := ClampToGamut(x, y, "C")
	if x != cx || y != cy {
		t.Errorf("clamped (%.3f, %.3f) still outside, re-clamps to (%.3f, %.3f)", x, y, cx, cy)
	}
}

func TestAverageLights(t *testing.T) {
	mk := func(on bool, bri *float64) Light {
		l := Light{On: OnOff{On: on}}
		if bri != nil {
			l.Dimming = &Dimming{Brightness: *bri}
		}
		return l
	}
	f := func(v float64) *float64 { return &v }

	if _, _, anyOn := AverageLights([]Light{mk(false, f(50))}); anyOn {
		t.Error("all-off should report anyOn=false")
	}
	_, bri, anyOn := AverageLights([]Light{mk(true, f(80)), mk(false, f(10)), mk(true, nil)})
	if !anyOn || !near(bri, 0.9, 0.001) {
		t.Errorf("bri = %.2f anyOn=%v, want 0.9 true", bri, anyOn)
	}
}

func TestAverageLightsZeroMirekUsesNeutralWhite(t *testing.T) {
	c, _, anyOn := AverageLights([]Light{{
		On:               OnOff{On: true},
		ColorTemperature: &ColorTemperature{Mirek: 0},
	}})
	if !anyOn {
		t.Fatal("expected the light to count as on")
	}
	if !(c.R > c.G && c.G > c.B && c.G > 0 && c.B > 0) {
		t.Fatalf("0 mirek should not render as saturated red: %+v", c)
	}
}

func TestKelvinApproxRGB2700IsWarm(t *testing.T) {
	c := KelvinApproxRGB(2700)
	if !(c.R > c.G && c.G > c.B) {
		t.Errorf("2700K = %+v, want R>G>B warm", c)
	}
	_ = color.RGBA{}
}
