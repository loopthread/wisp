package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"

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
	Paired        bool
	WaitingForKey bool
	Connected     bool
	Bridge        *BridgeDTO
	Rooms         []RoomDTO
	Lights        []LightDTO
	Error         string
}

type DiscoveredDTO struct {
	Name     string
	Host     string
	IP       string
	Port     int
	BridgeID string
	ModelID  string
}

type DiscoverResultDTO struct {
	Bridges []DiscoveredDTO
	Error   string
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
		on := hue.OnPatch(p.On)
		patch.On = on.On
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
	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	hubState    *Hub
	bridgeHost  string
	bridgeID    string
	pendingErr  string
	OnPaired    func(host, bridgeID, fingerprint string) error
	OnForgotten func()
	OnQuit      func()

	updateMu       sync.Mutex
	updater        *updater.Updater
	lastUpdate     *UpdateStatusDTO
	pendingRelease *updater.Release
	updateForce    atomic.Bool
}

func NewWispService() *WispService { return &WispService{} }

// setHub is called by main when live control is bootstrapped/torn down.
func (s *WispService) setHub(h *Hub) {
	s.mu.Lock()
	s.hubState = h
	if h != nil {
		s.pendingErr = ""
	}
	s.mu.Unlock()
}

func (s *WispService) hub() *Hub {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hubState
}

func (s *WispService) setBridgeIdentity(host, bridgeID string) {
	s.mu.Lock()
	s.bridgeHost = host
	s.bridgeID = bridgeID
	if host == "" && bridgeID == "" {
		s.pendingErr = ""
	}
	s.mu.Unlock()
}

func (s *WispService) bridgeIdentity() (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bridgeHost, s.bridgeID
}

func (s *WispService) setPendingBridgeError(message string) {
	s.mu.Lock()
	s.pendingErr = message
	s.mu.Unlock()
}

func (s *WispService) pendingBridgeError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pendingErr
}

// bridgeTarget resolves the stored Bridge identity and certificate pin.
// A non-nil keyErr with host and fingerprint set means the Bridge is paired
// but its key cannot be read yet (typically the login keychain is still
// starting); the caller can retry instead of treating it as unpaired.
func bridgeTarget() (host, bridgeID, key, fingerprint string, configured bool, keyErr error) {
	cfg, err := store.LoadConfig()
	if err != nil {
		log.Printf("wisp: load config: %v", err)
		cfg = &store.Config{}
	}
	host, bridgeID = cfg.BridgeHost, cfg.BridgeID
	fingerprint = cfg.CertFingerprint
	if envHost := os.Getenv("WISP_BRIDGE_HOST"); envHost != "" {
		host = envHost
	}
	if envFingerprint := os.Getenv("WISP_HUE_CERT_FINGERPRINT"); envFingerprint != "" {
		fingerprint = envFingerprint
	}
	if envKey := os.Getenv("WISP_HUE_KEY"); envKey != "" {
		return host, bridgeID, envKey, fingerprint, host != "" && fingerprint != "", nil
	}
	if host == "" {
		return "", "", "", "", false, nil
	}
	if bridgeID == "" {
		bridgeID = host
	}
	if fingerprint == "" {
		log.Printf("wisp: bridge has no saved certificate pin; open Wisp to pair again")
		return host, bridgeID, "", "", false, nil
	}
	key, err = store.LoadKey(bridgeID)
	if err != nil {
		log.Printf("wisp: %v", err)
		return host, bridgeID, "", fingerprint, false, err
	}
	return host, bridgeID, key, fingerprint, true, nil
}

func colorHex(color *hue.Color) string {
	if color == nil {
		return ""
	}
	rgb := hue.XYToRGB(color.XY.X, color.XY.Y, color.GamutType)
	return fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
}

// GetState returns a coherent snapshot without performing network or keychain I/O.
func (s *WispService) GetState() StateDTO {
	h := s.hub()
	host, bridgeID := s.bridgeIdentity()
	if h == nil {
		if host == "" && bridgeID == "" {
			return StateDTO{Paired: false, Rooms: []RoomDTO{}, Lights: []LightDTO{}}
		}
		// A stored Bridge whose key is not readable yet is still paired:
		// the window waits for the keychain instead of offering setup again.
		return StateDTO{
			Paired:        true,
			WaitingForKey: true,
			Connected:     false,
			Bridge: &BridgeDTO{
				ProductName: "Hue Bridge",
				Name:        "Hue Bridge",
				Host:        host,
				BridgeID:    bridgeID,
			},
			Rooms:  []RoomDTO{},
			Lights: []LightDTO{},
			Error:  s.pendingBridgeError(),
		}
	}
	snapshot := h.Snapshot()
	state := StateDTO{
		Paired:    true,
		Connected: snapshot.Connected,
		Bridge: &BridgeDTO{
			ProductName: "Hue Bridge",
			Name:        "Hue Bridge",
			Host:        host,
			BridgeID:    bridgeID,
		},
		Rooms:  []RoomDTO{},
		Lights: []LightDTO{},
		Error:  snapshot.LastError,
	}

	lights := make([]hue.Light, 0, len(snapshot.Lights))
	for _, light := range snapshot.Lights {
		lights = append(lights, light)
	}
	sort.Slice(lights, func(i, j int) bool { return lights[i].Metadata.Name < lights[j].Metadata.Name })
	for _, light := range lights {
		dto := LightDTO{
			ID:              light.ID,
			Name:            light.Metadata.Name,
			On:              light.On.On,
			SupportsDimming: light.SupportsDimming(),
			SupportsTemp:    light.SupportsTemp(),
			SupportsColor:   light.SupportsColor(),
		}
		if light.Dimming != nil {
			dto.HasBrightness = true
			dto.Brightness = light.Dimming.Brightness
		}
		if light.ColorTemperature != nil {
			dto.HasTemp = true
			dto.Mirek = light.ColorTemperature.Mirek
			if light.ColorTemperature.MirekSchema != nil {
				dto.MirekMin = light.ColorTemperature.MirekSchema.MirekMinimum
				dto.MirekMax = light.ColorTemperature.MirekSchema.MirekMaximum
			}
		}
		if light.Color != nil {
			dto.HasColor = true
			dto.X = light.Color.XY.X
			dto.Y = light.Color.XY.Y
			dto.GamutType = light.Color.GamutType
			dto.ColorHex = colorHex(light.Color)
		}
		state.Lights = append(state.Lights, dto)
	}

	favourites := make(map[string]bool, len(snapshot.FavouriteRoomIDs))
	for _, id := range snapshot.FavouriteRoomIDs {
		favourites[id] = true
	}
	rooms := append([]hue.Room(nil), snapshot.Rooms...)
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].Metadata.Name < rooms[j].Metadata.Name })
	defaultRoomID := snapshot.DefaultRoomID
	if len(rooms) > 0 {
		found := false
		for _, room := range rooms {
			if room.ID == defaultRoomID {
				found = true
				break
			}
		}
		if !found {
			// Match Hub.DefaultRoom: when the saved room is gone (or was
			// never set), the first room alphabetically is the default.
			defaultRoomID = rooms[0].ID
		}
	}
	for _, room := range rooms {
		roomLights := snapshotRoomLights(snapshot, room)
		roomState := stateOfSnapshot(snapshot, room)
		dim, temp, col := roomSupports(roomLights)
		dto := RoomDTO{
			ID:              room.ID,
			Name:            room.Metadata.Name,
			GroupedLightID:  room.GroupedLightID(),
			LightIDs:        []string{},
			On:              roomState.On,
			Brightness:      roomState.Brightness,
			HasBrightness:   roomState.HasBrightness,
			Mirek:           roomState.Mirek,
			HasTemp:         roomState.HasTemp,
			ColorHex:        colorHex(roomState.Color),
			SupportsDimming: dim,
			SupportsTemp:    temp,
			SupportsColor:   col,
			IsFavourite:     favourites[room.ID],
			IsDefault:       room.ID == defaultRoomID,
		}
		for _, light := range roomLights {
			dto.LightIDs = append(dto.LightIDs, light.ID)
		}
		state.Rooms = append(state.Rooms, dto)
	}
	return state
}

// Discover scans the LAN for Hue Bridges (mDNS, ~6s).
func (s *WispService) Discover() DiscoverResultDTO {
	bridges, err := hue.Discover(6 * time.Second)
	if err != nil {
		log.Printf("wisp: discover: %v", err)
		return DiscoverResultDTO{Error: err.Error()}
	}
	out := make([]DiscoveredDTO, 0, len(bridges))
	for _, bridge := range bridges {
		out = append(out, DiscoveredDTO{
			Name: bridge.Name, Host: bridge.Host, IP: bridge.IP, Port: bridge.Port,
			BridgeID: bridge.BridgeID, ModelID: bridge.ModelID,
		})
	}
	return DiscoverResultDTO{Bridges: out}
}

// Pair runs the link-button pairing flow, stores the key and certificate pin,
// then bootstraps live control via OnPaired.
func (s *WispService) Pair(host, bridgeID string) ActionResultDTO {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	key, fingerprint, err := hue.Pair(context.Background(), host, 35*time.Second)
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
	if err := store.UpdateConfig(func(cfg *store.Config) error {
		cfg.BridgeHost = host
		cfg.BridgeID = account
		cfg.CertFingerprint = fingerprint
		cfg.DefaultRoomID = ""
		cfg.FavouriteRoomIDs = nil
		return nil
	}); err != nil {
		_ = store.DeleteKey(account)
		return ActionResultDTO{Error: "paired, but saving config failed: " + err.Error()}
	}
	log.Printf("wisp: paired with bridge at %s", host)
	s.setBridgeIdentity(host, account)
	if s.OnPaired != nil {
		if err := s.OnPaired(host, account, fingerprint); err != nil {
			s.setBridgeIdentity(host, account)
			s.setPendingBridgeError(err.Error())
			return ActionResultDTO{Error: "paired, but live control could not start: " + err.Error()}
		}
	}
	return ActionResultDTO{Success: true}
}

// Forget removes the stored bridge, key and preferences and tears down live control.
func (s *WispService) Forget() ActionResultDTO {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	cfg, err := store.LoadConfig()
	if err != nil {
		return ActionResultDTO{Error: "could not read the saved Bridge configuration: " + err.Error()}
	}
	bridgeID := cfg.BridgeID
	if bridgeID == "" {
		// Older configs stored the key under the host because pairing did
		// not always have a Bridge ID.
		bridgeID = cfg.BridgeHost
	}
	if err := store.UpdateConfig(func(cfg *store.Config) error {
		cfg.BridgeHost = ""
		cfg.BridgeID = ""
		cfg.CertFingerprint = ""
		cfg.DefaultRoomID = ""
		cfg.FavouriteRoomIDs = nil
		return nil
	}); err != nil {
		return ActionResultDTO{Error: "could not clear the saved Bridge configuration: " + err.Error()}
	}
	var keyErr error
	if bridgeID != "" {
		keyErr = store.DeleteKey(bridgeID)
	}
	s.setHub(nil)
	s.setBridgeIdentity("", "")
	if s.OnForgotten != nil {
		s.OnForgotten()
	}
	if keyErr != nil {
		return ActionResultDTO{Error: "Bridge forgotten, but the saved key could not be removed: " + keyErr.Error()}
	}
	return ActionResultDTO{Success: true}
}

// --- Control -----------------------------------------------------------

func (s *WispService) SetLight(lightID string, patch PatchDTO) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	gamut := "C"
	if light, ok := h.LightByID(lightID); ok && light.Color != nil && light.Color.GamutType != "" {
		gamut = light.Color.GamutType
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
	if err := h.SetRoom(roomID, patch.toHue(roomGamut(h, roomID))); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func roomGamut(h *Hub, roomID string) string {
	room, ok := h.RoomByID(roomID)
	if !ok {
		return "C"
	}
	for _, light := range h.RoomLights(room) {
		if light.Color != nil && light.Color.GamutType != "" {
			return light.Color.GamutType
		}
	}
	return "C"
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

func (s *WispService) SetDefaultRoom(roomID string) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	if err := h.SetDefaultRoom(roomID); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}

func (s *WispService) ToggleFavourite(roomID string) ActionResultDTO {
	h := s.hub()
	if h == nil {
		return ActionResultDTO{Error: "not paired"}
	}
	if err := h.ToggleFavourite(roomID); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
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
	for _, preset := range hue.ColourPresets {
		out = append(out, ColourPresetDTO{Name: preset.Name, Hex: preset.Hex()})
	}
	return out
}

// --- Updates -----------------------------------------------------------

// UpdateStatusDTO is the updater state shown in Preferences.
type UpdateStatusDTO struct {
	CurrentVersion string
	Channel        string
	State          string
	Available      bool
	Version        string
	Notes          string
	Error          string
}

// setUpdater is called by main once the Wails application exists.
func (s *WispService) setUpdater(u *updater.Updater) {
	s.updateMu.Lock()
	s.updater = u
	s.updateMu.Unlock()
}

func (s *WispService) getUpdater() *updater.Updater {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.updater
}

// updateChannel resolves the persisted channel; the manifest provider
// calls it on every check.
func (s *WispService) updateChannel() string {
	cfg, err := store.LoadConfig()
	if err != nil {
		log.Printf("wisp: load update channel: %v", err)
		return "stable"
	}
	if cfg.UpdateChannel == "unstable" {
		return "unstable"
	}
	return "stable"
}

// SetUpdateChannel persists the update channel (stable or unstable).
func (s *WispService) SetUpdateChannel(channel string) ActionResultDTO {
	if channel != "stable" && channel != "unstable" {
		return ActionResultDTO{Error: "unknown update channel"}
	}
	previous := s.updateChannel()
	if previous != channel {
		if u := s.getUpdater(); u != nil && u.State() == updater.StateReady {
			return ActionResultDTO{Error: "restart Wisp to finish the staged update before changing channels"}
		}
	}
	if err := store.UpdateConfig(func(cfg *store.Config) error {
		cfg.UpdateChannel = channel
		return nil
	}); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	if previous == channel {
		return ActionResultDTO{Success: true}
	}
	// An explicit switch must offer the target channel's newest build even
	// when SemVer calls it a downgrade.
	s.updateForce.Store(true)
	s.updateMu.Lock()
	s.lastUpdate = nil
	s.pendingRelease = nil
	s.updateMu.Unlock()
	return ActionResultDTO{Success: true}
}

// forceNextUpdateCheck reports a channel switch that has not been checked yet.
// It runs on the updater goroutine; the flag itself is atomic.
func (s *WispService) forceNextUpdateCheck() bool { return s.updateForce.Load() }

func (s *WispService) consumeUpdateForce() { s.updateForce.Store(false) }

// UpdateStatus reports the updater state and the last check result.
func (s *WispService) UpdateStatus() UpdateStatusDTO {
	channel := s.updateChannel()
	state := "unconfigured"
	if u := s.getUpdater(); u != nil {
		state = string(u.State())
	}
	s.updateMu.Lock()
	dto := buildUpdateStatus(appVersion, channel, state, s.lastUpdate)
	s.updateMu.Unlock()
	return dto
}

// buildUpdateStatus merges the live updater phase with the last check result.
// The live phase wins: a release that was "available" is no longer offerable
// once the updater has staged it and is waiting for a restart.
func buildUpdateStatus(currentVersion, channel, state string, last *UpdateStatusDTO) UpdateStatusDTO {
	dto := UpdateStatusDTO{CurrentVersion: currentVersion, Channel: channel, State: state}
	if last != nil {
		dto.Version, dto.Notes, dto.Error = last.Version, last.Notes, last.Error
		dto.Available = state == string(updater.StateAvailable) && last.Available
	}
	return dto
}

// CheckForUpdate queries the selected channel for a newer release.
func (s *WispService) CheckForUpdate() UpdateStatusDTO {
	dto := UpdateStatusDTO{CurrentVersion: appVersion, Channel: s.updateChannel()}
	u := s.getUpdater()
	if u == nil {
		dto.State = "unconfigured"
		dto.Error = "the updater is not available"
		return dto
	}
	switch u.State() {
	case updater.StateReady:
		// A staged update survives a webview reload; do not replace the
		// "restart to finish" state with a fresh "available" result.
		return s.UpdateStatus()
	case updater.StateChecking:
		dto.State = string(u.State())
		dto.Error = "an update check is already running"
		return dto
	case updater.StateDownloading, updater.StateVerifying, updater.StateInstalling:
		dto.State = string(u.State())
		dto.Error = "an update is already being installed"
		return dto
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	release, err := u.Check(ctx)
	var pending *updater.Release
	switch {
	case err != nil:
		dto.State = string(u.State())
		dto.Error = err.Error()
	case release == nil:
		dto.State = string(updater.StateUpToDate)
	default:
		dto.State = string(updater.StateAvailable)
		dto.Available = true
		dto.Version = release.Version
		dto.Notes = release.Notes
		pending = release
	}
	s.updateMu.Lock()
	s.pendingRelease = pending
	s.lastUpdate = &dto
	s.updateMu.Unlock()
	return dto
}

// InstallUpdate downloads, verifies and stages the pending update.
func (s *WispService) InstallUpdate() ActionResultDTO {
	u := s.getUpdater()
	if u == nil {
		return ActionResultDTO{Error: "the updater is not available"}
	}
	if u.State() == updater.StateReady {
		return ActionResultDTO{Error: "an update is already staged; restart Wisp to finish installing it"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := u.DownloadAndInstall(ctx); err != nil {
		s.recordUpdateError(u, err)
		return ActionResultDTO{Error: err.Error()}
	}
	s.recordInstalledUpdate(u)
	return ActionResultDTO{Success: true}
}

// recordUpdateError keeps the failure visible if the window reloads after a
// failed download or verification.
func (s *WispService) recordUpdateError(u *updater.Updater, updateErr error) {
	channel := s.updateChannel()
	s.updateMu.Lock()
	if s.lastUpdate == nil {
		s.lastUpdate = &UpdateStatusDTO{CurrentVersion: appVersion}
	}
	s.lastUpdate.Channel = channel
	s.lastUpdate.State = string(u.State())
	s.lastUpdate.Available = false
	s.lastUpdate.Error = updateErr.Error()
	s.updateMu.Unlock()
}

// recordInstalledUpdate keeps UpdateStatus in step with a staged release,
// even if the window reloads before the user restarts.
func (s *WispService) recordInstalledUpdate(u *updater.Updater) {
	channel := s.updateChannel()
	s.updateMu.Lock()
	if s.lastUpdate == nil {
		s.lastUpdate = &UpdateStatusDTO{CurrentVersion: appVersion}
	}
	s.lastUpdate.Channel = channel
	s.lastUpdate.State = string(u.State())
	s.lastUpdate.Available = false
	s.lastUpdate.Error = ""
	s.updateMu.Unlock()
}

func installerArtifact(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".exe", ".dmg":
		return true
	}
	return false
}

func launchInstaller(path string) error {
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// RestartForUpdate finishes the staged update. Linux and unstable builds
// swap the staged payload in and restart Wisp; stable Windows installers and
// macOS DMGs are opened so their installer flow can finish the update, then
// Wisp quits.
func (s *WispService) RestartForUpdate() ActionResultDTO {
	u := s.getUpdater()
	if u == nil {
		return ActionResultDTO{Error: "the updater is not available"}
	}
	s.updateMu.Lock()
	pending := s.pendingRelease
	s.updateMu.Unlock()
	if pending != nil && installerArtifact(pending.Artifact.Filename) {
		path := u.DownloadedPath()
		if path == "" {
			return ActionResultDTO{Error: "the update installer is not available; download it again"}
		}
		if err := launchInstaller(path); err != nil {
			return ActionResultDTO{Error: "could not open the update installer: " + err.Error()}
		}
		if s.OnQuit != nil {
			s.OnQuit()
		}
		return ActionResultDTO{Success: true}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := u.Restart(ctx); err != nil {
		return ActionResultDTO{Error: err.Error()}
	}
	return ActionResultDTO{Success: true}
}
