package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"wisp/internal/autostart"
	"wisp/internal/hue"
	"wisp/internal/store"
)

// DTOs exchanged with the frontend (Wails generates TS interfaces).

type BridgeDTO struct {
	Name        string
	ProductName string
	Host        string
	BridgeID    string
}

type LightDTO struct {
	ID              string
	Name            string
	On              bool
	Brightness      float64
	HasBrightness   bool
	Mirek           int
	HasTemp         bool
	MirekMin        int
	MirekMax        int
	X               float64
	Y               float64
	HasColor        bool
	GamutType       string
	ColorHex        string
	SupportsDimming bool
	SupportsTemp    bool
	SupportsColor   bool
}

type RoomDTO struct {
	ID              string
	Name            string
	GroupedLightID  string
	LightIDs        []string
	On              bool
	Brightness      float64
	HasBrightness   bool
	Mirek           int
	HasTemp         bool
	ColorHex        string
	SupportsDimming bool
	SupportsTemp    bool
	SupportsColor   bool
	IsFavourite     bool
	IsDefault       bool
}

type StateDTO struct {
	Paired    bool
	Connected bool
	Bridge    *BridgeDTO
	Rooms     []RoomDTO
	Lights    []LightDTO
	Error     string
}

type DiscoveredDTO struct {
	Name     string
	Host     string
	IP       string
	Port     int
	BridgeID string
	ModelID  string
}

type ColourPresetDTO struct {
	Name string
	Hex  string
}

// PatchDTO is a frontend control request; Has* flags mark set fields.
type PatchDTO struct {
	HasOn         bool
	On            bool
	HasBrightness bool
	Brightness    float64
	HasMirek      bool
	Mirek         int
	HasRGB        bool
	R             int
	G             int
	B             int
}

func (p PatchDTO) toHue(gamut string) hue.Patch {
	var patch hue.Patch
	if p.HasOn {
		o := hue.OnPatch(p.On)
		patch.On = o.On
	}
	if p.HasBrightness {
		patch.Dimming = &hue.Dimming{Brightness: p.Brightness}
	}
	if p.HasMirek {
		patch.ColorTemp = &hue.ColorTempPatch{Mirek: p.Mirek}
	}
	if p.HasRGB {
		x, y := hue.RGBToXY(clamp255(p.R), clamp255(p.G), clamp255(p.B), gamut)
		patch.Color = &hue.Color{XY: hue.XY{X: x, Y: y}, GamutType: gamut}
	}
	return patch
}

func clamp255(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

type ActionResultDTO struct {
	Success bool
	Error   string
}

// WispService is the frontend-facing service.
type WispService struct {
	mu          sync.RWMutex
	hubState    *Hub
	OnPaired    func(host, bridgeID string)
	OnForgotten func()
}

func NewWispService() *WispService { return &WispService{} }

// setHub is called by main when live control is bootstrapped/torn down.
// Unexported so it is not exposed in the frontend bindings.
func (s *WispService) setHub(h *Hub) {
	s.mu.Lock()
	s.hubState = h
	s.mu.Unlock()
}

func (s *WispService) hub() *Hub {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hubState
}

// bridgeTarget resolves host+key from env overrides (dev) or stored config.
func bridgeTarget() (host, bridgeID, key string, configured bool) {
	cfg, err := store.LoadConfig()
	if err != nil {
		log.Printf("wisp: load config: %v", err)
		cfg = &store.Config{}
	}
	host, bridgeID = cfg.BridgeHost, cfg.BridgeID
	if envHost := os.Getenv("WISP_BRIDGE_HOST"); envHost != "" {
		host = envHost
	}
	if envKey := os.Getenv("WISP_HUE_KEY"); envKey != "" {
		return host, bridgeID, envKey, host != ""
	}
	if host == "" {
		return "", "", "", false
	}
	if bridgeID == "" {
		bridgeID = host
	}
	k, err := store.LoadKey(bridgeID)
	if err != nil {
		log.Printf("wisp: %v", err)
		return host, bridgeID, "", false
	}
	return host, bridgeID, k, true
}

func colorHex(c *hue.Color) string {
	if c == nil {
		return ""
	}
	rgb := hue.XYToRGB(c.XY.X, c.XY.Y, c.GamutType)
	return fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
}

// GetState returns current paired state from the hub snapshot.
func (s *WispService) GetState() StateDTO {
	h := s.hub()
	if h == nil {
		return StateDTO{Paired: false, Rooms: []RoomDTO{}, Lights: []LightDTO{}}
	}
	h.EnsureRefreshed()

	host, bridgeID, _, _ := bridgeTarget()
	state := StateDTO{
		Paired:    true,
		Connected: h.Connected(),
		Bridge: &BridgeDTO{
			ProductName: "Hue Bridge",
			Name:        "Hue Bridge",
			Host:        host,
			BridgeID:    bridgeID,
		},
		Rooms:  []RoomDTO{},
		Lights: []LightDTO{},
	}
	if !h.Connected() {
		if msg := h.LastError(); msg != "" {
			state.Error = msg
		}
	}

	defRoom, hasDef := h.DefaultRoom()
	for _, l := range h.Lights() {
		dto := LightDTO{
			ID:              l.ID,
			Name:            l.Metadata.Name,
			On:              l.On.On,
			SupportsDimming: l.SupportsDimming(),
			SupportsTemp:    l.SupportsTemp(),
			SupportsColor:   l.SupportsColor(),
		}
		if l.Dimming != nil {
			dto.HasBrightness = true
			dto.Brightness = l.Dimming.Brightness
		}
		if l.ColorTemperature != nil {
			dto.HasTemp = true
			dto.Mirek = l.ColorTemperature.Mirek
			if l.ColorTemperature.MirekSchema != nil {
				dto.MirekMin = l.ColorTemperature.MirekSchema.MirekMinimum
				dto.MirekMax = l.ColorTemperature.MirekSchema.MirekMaximum
			}
		}
		if l.Color != nil {
			dto.HasColor = true
			dto.X = l.Color.XY.X
			dto.Y = l.Color.XY.Y
			dto.GamutType = l.Color.GamutType
			dto.ColorHex = colorHex(l.Color)
		}
		state.Lights = append(state.Lights, dto)
	}

	for _, room := range h.Rooms() {
		lights := h.RoomLights(room)
		st := h.StateOf(room)
		dim, temp, col := roomSupports(lights)
		dto := RoomDTO{
			ID:              room.ID,
			Name:            room.Metadata.Name,
			GroupedLightID:  room.GroupedLightID(),
			LightIDs:        []string{},
			On:              st.On,
			Brightness:      st.Brightness,
			HasBrightness:   st.HasBrightness,
			Mirek:           st.Mirek,
			HasTemp:         st.HasTemp,
			ColorHex:        colorHex(st.Color),
			SupportsDimming: dim,
			SupportsTemp:    temp,
			SupportsColor:   col,
			IsFavourite:     h.IsFavourite(room.ID),
			IsDefault:       hasDef && room.ID == defRoom.ID,
		}
		for _, l := range lights {
			dto.LightIDs = append(dto.LightIDs, l.ID)
		}
		state.Rooms = append(state.Rooms, dto)
	}
	return state
}

// Discover scans the LAN for Hue Bridges (mDNS, ~6s).
func (s *WispService) Discover() []DiscoveredDTO {
	bridges, err := hue.Discover(6 * time.Second)
	if err != nil {
		log.Printf("wisp: discover: %v", err)
		return []DiscoveredDTO{}
	}
	out := make([]DiscoveredDTO, 0, len(bridges))
	for _, b := range bridges {
		out = append(out, DiscoveredDTO{
			Name: b.Name, Host: b.Host, IP: b.IP, Port: b.Port,
			BridgeID: b.BridgeID, ModelID: b.ModelID,
		})
	}
	return out
}

// Pair runs the link-button pairing flow against host (blocks up to
// ~35s while waiting for the button press), then stores the key and
// bootstraps live control via OnPaired.
func (s *WispService) Pair(host, bridgeID string) ActionResultDTO {
	key, err := hue.Pair(context.Background(), host, 35*time.Second)
	if err != nil {
		log.Printf("wisp: pair with %s failed: %v", host, err)
		return ActionResultDTO{Error: err.Error()}
	}
	account := bridgeID
	if account == "" {
		account = host
	}
	if err := store.SaveKey(account, key); err != nil {
		return ActionResultDTO{Error: "paired, but storing the key failed: " + err.Error()}
	}
	cfg, _ := store.LoadConfig()
	if cfg == nil {
		cfg = &store.Config{}
	}
	cfg.BridgeHost = host
	cfg.BridgeID = account
	if err := store.SaveConfig(cfg); err != nil {
		return ActionResultDTO{Error: "paired, but saving config failed: " + err.Error()}
	}
	log.Printf("wisp: paired with bridge at %s", host)
	if s.OnPaired != nil {
		s.OnPaired(host, account)
	}
	return ActionResultDTO{Success: true}
}

// Forget removes the stored bridge + key and tears down live control.
func (s *WispService) Forget() bool {
	cfg, _ := store.LoadConfig()
	if cfg != nil {
		if cfg.BridgeID != "" {
			store.DeleteKey(cfg.BridgeID)
		}
		cfg.BridgeHost = ""
		cfg.BridgeID = ""
		cfg.DefaultRoomID = ""
		cfg.FavouriteRoomIDs = nil
		_ = store.SaveConfig(cfg)
	}
	s.setHub(nil)
	if s.OnForgotten != nil {
		s.OnForgotten()
	}
	return true
}

// --- Control -----------------------------------------------------------

func (s *WispService) SetLight(lightID string, patch PatchDTO) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	gamut := "C"
	if l, ok := h.LightByID(lightID); ok && l.Color != nil && l.Color.GamutType != "" {
		gamut = l.Color.GamutType
	}
	if err := h.SetLight(lightID, patch.toHue(gamut)); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func (s *WispService) SetRoom(roomID string, patch PatchDTO) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	if err := h.SetRoom(roomID, patch.toHue("C")); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func (s *WispService) ToggleRoom(roomID string) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	if err := h.ToggleRoom(roomID); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func (s *WispService) SetAll(on bool) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	if err := h.SetAll(on); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func (s *WispService) SetDefaultRoom(roomID string) bool {
	if h := s.hub(); h != nil {
		h.SetDefaultRoom(roomID)
	}
	return true
}

func (s *WispService) ToggleFavourite(roomID string) bool {
	if h := s.hub(); h != nil {
		h.ToggleFavourite(roomID)
	}
	return true
}

// StartupEnabled reports whether Wisp is registered to start on login.
func (s *WispService) StartupEnabled() bool { return autostart.Enabled() }

// SetStartupEnabled registers/removes the login item.
func (s *WispService) SetStartupEnabled(on bool) ActionResultDTO {
	if err := autostart.SetEnabled(on); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

// AppVersion returns the running build's version string.
func (s *WispService) AppVersion() string { return appVersion }

// LogPath returns the log file path (shown in Preferences/About).
func (s *WispService) LogPath() string { return logFilePath }

// ColourPresets returns the shared preset list for tray + window.
func (s *WispService) ColourPresets() []ColourPresetDTO {
	out := make([]ColourPresetDTO, 0, len(hue.ColourPresets))
	for _, p := range hue.ColourPresets {
		out = append(out, ColourPresetDTO{Name: p.Name, Hex: p.Hex()})
	}
	return out
}
