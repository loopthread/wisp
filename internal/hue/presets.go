package hue

import "fmt"

// ColourPreset is a named preset colour, defined in sRGB and converted
// to CIE xy (gamut-clamped) when sent to the Bridge.
type ColourPreset struct {
	Name string
	R    uint8
	G    uint8
	B    uint8
}

func (p ColourPreset) Hex() string {
	return fmt.Sprintf("#%02X%02X%02X", p.R, p.G, p.B)
}

// ColourPresets is the hardcoded tray/window preset list (DESIGN.md §4.2).
var ColourPresets = []ColourPreset{
	{Name: "Soft White", R: 0xFF, G: 0xF1, B: 0xD6},
	{Name: "Warm White", R: 0xFF, G: 0xD9, B: 0xA3},
	{Name: "Amber", R: 0xFF, G: 0xB3, B: 0x47},
	{Name: "Yellow", R: 0xFF, G: 0xE1, B: 0x4D},
	{Name: "Green", R: 0x6F, G: 0xE3, B: 0x8B},
	{Name: "Teal", R: 0x4D, G: 0xD0, B: 0xC4},
	{Name: "Blue", R: 0x5B, G: 0x8C, B: 0xFF},
	{Name: "Purple", R: 0xB0, G: 0x7C, B: 0xFF},
	{Name: "Pink", R: 0xFF, G: 0x7A, B: 0xC3},
	{Name: "Red", R: 0xFF, G: 0x5A, B: 0x4D},
}

// TempPreset is a named colour-temperature preset (Kelvin).
type TempPreset struct {
	Name   string
	Kelvin int
}

// TempPresets is the hardcoded tray preset list (DESIGN.md §4.2).
var TempPresets = []TempPreset{
	{Name: "Warm", Kelvin: 2200},
	{Name: "Soft", Kelvin: 2700},
	{Name: "Neutral", Kelvin: 4000},
	{Name: "Daylight", Kelvin: 5500},
	{Name: "Cool", Kelvin: 6500},
}

// BrightnessPresets is the hardcoded tray preset list (percent).
var BrightnessPresets = []float64{10, 25, 50, 75, 100}
