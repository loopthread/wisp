// Package hue is a hand-rolled client for the Philips Hue CLIP API v2
// (Bridge v2 only, local network).
package hue

// ResourceRef is a CLIP v2 reference to another resource.
type ResourceRef struct {
	RID   string `json:"rid"`
	RType string `json:"rtype"`
}

// Metadata is present on most resources.
type Metadata struct {
	Name      string `json:"name"`
	Archetype string `json:"archetype,omitempty"`
}

// Room is a CLIP v2 room. Its control target is the grouped_light in
// Services; Children references its lights.
type Room struct {
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	Metadata Metadata      `json:"metadata"`
	Children []ResourceRef `json:"children"`
	Services []ResourceRef `json:"services"`
}

// GroupedLightID returns the rid of the room's grouped_light service.
func (r Room) GroupedLightID() string {
	for _, s := range r.Services {
		if s.RType == "grouped_light" {
			return s.RID
		}
	}
	return ""
}

// OnOff is the nested on/off state used throughout CLIP v2.
type OnOff struct {
	On bool `json:"on"`
}

// Dimming is brightness 0..100, present on dimmable lights.
type Dimming struct {
	Brightness float64 `json:"brightness"`
}

// MirekSchema is the supported colour-temperature range (mired).
type MirekSchema struct {
	MirekMinimum int `json:"mirek_minimum"`
	MirekMaximum int `json:"mirek_maximum"`
}

// ColorTemperature is present on temp-capable lights. When the light
// is in colour (xy) mode rather than colour-temperature mode the
// Bridge reports mirek as null (decoding to 0 here; the accompanying
// mirek_valid flag is false), while still advertising the schema: the
// capability is stable, only the current mirek is invalid. Validity is
// therefore keyed on Mirek > 0 throughout the hub.
type ColorTemperature struct {
	Mirek       int          `json:"mirek"`
	MirekSchema *MirekSchema `json:"mirek_schema,omitempty"`
}

// XY is a CIE xy colour coordinate.
type XY struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Color is present on colour-capable lights.
type Color struct {
	XY        XY     `json:"xy"`
	GamutType string `json:"gamut_type"`
}

// Light is a CLIP v2 light resource.
type Light struct {
	ID               string            `json:"id"`
	Type             string            `json:"type"`
	Metadata         Metadata          `json:"metadata"`
	On               OnOff             `json:"on"`
	Dimming          *Dimming          `json:"dimming,omitempty"`
	ColorTemperature *ColorTemperature `json:"color_temperature,omitempty"`
	Color            *Color            `json:"color,omitempty"`
}

func (l Light) SupportsDimming() bool { return l.Dimming != nil }
func (l Light) SupportsTemp() bool    { return l.ColorTemperature != nil }
func (l Light) SupportsColor() bool   { return l.Color != nil }

// Device is a CLIP v2 device: a physical light whose services include
// its light resource. Room children reference devices, so resolving
// room -> lights goes room -> device -> light service.
type Device struct {
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	Services []ResourceRef `json:"services"`
}

// Bridge is the CLIP v2 bridge resource.
type Bridge struct {
	ID              string `json:"id"`
	Type            string `json:"type"`
	BridgeID        string `json:"bridge_id"`
	ProductName     string `json:"product_name"`
	HardwareVersion string `json:"hardware_version,omitempty"`
}
