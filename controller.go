package main

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"sync"
	"time"

	"wisp/internal/hue"
	"wisp/internal/store"
)

// Hub is the single in-memory model of Bridge state. The tray menu,
// tray icon and frontend all render from it. It is fed by an initial
// fetch, the CLIP v2 SSE event stream, and a 30s reconciliation poll.
type Hub struct {
	client *hue.Client

	mu        sync.RWMutex
	rooms     []hue.Room
	lights    map[string]hue.Light
	devices   map[string]hue.Device
	grouped   map[string]hue.GroupedLight
	connected bool
	refreshed bool
	lastError string
	cfg       *store.Config

	notifyCh  chan struct{}
	refreshCh chan struct{} // coalesced post-write reconcile requests
	OnChange  func()        // debounced ~150ms, called after state changes
}

func NewHub(client *hue.Client, cfg *store.Config) *Hub {
	if cfg == nil {
		cfg = &store.Config{}
	}
	return &Hub{
		client:    client,
		lights:    map[string]hue.Light{},
		devices:   map[string]hue.Device{},
		grouped:   map[string]hue.GroupedLight{},
		cfg:       cfg,
		notifyCh:  make(chan struct{}, 1),
		refreshCh: make(chan struct{}, 1),
	}
}

func (h *Hub) notify() {
	select {
	case h.notifyCh <- struct{}{}:
	default:
	}
}

// scheduleRefresh queues a coalesced full re-fetch (consumed by Run).
// It makes post-write state converge on Bridge truth quickly instead
// of waiting for the 30s poll, without a fetch per slider tick.
func (h *Hub) scheduleRefresh() {
	select {
	case h.refreshCh <- struct{}{}:
	default:
	}
}

func (h *Hub) setConnected(v bool) {
	h.mu.Lock()
	changed := h.connected != v
	h.connected = v
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}

func (h *Hub) LastError() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.lastError
}

func (h *Hub) Connected() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.connected
}

// Refresh fetches rooms, lights and grouped-light state from the Bridge.
func (h *Hub) Refresh() error {
	fail := func(err error) error {
		h.mu.Lock()
		h.lastError = err.Error()
		h.mu.Unlock()
		h.setConnected(false)
		return err
	}
	rooms, err := h.client.ListRooms()
	if err != nil {
		return fail(err)
	}
	lights, err := h.client.ListLights()
	if err != nil {
		return fail(err)
	}
	grouped, err := h.client.ListGroupedLights()
	if err != nil {
		return fail(err)
	}
	devices, err := h.client.ListDevices()
	if err != nil {
		return fail(err)
	}
	h.mu.Lock()
	h.rooms = rooms
	h.lights = make(map[string]hue.Light, len(lights))
	for _, l := range lights {
		h.lights[l.ID] = l
	}
	h.devices = make(map[string]hue.Device, len(devices))
	for _, d := range devices {
		h.devices[d.ID] = d
	}
	h.grouped = make(map[string]hue.GroupedLight, len(grouped))
	for _, g := range grouped {
		h.grouped[g.ID] = g
	}
	h.connected = true
	h.refreshed = true
	h.lastError = ""
	h.mu.Unlock()
	h.notify()
	return nil
}

// EnsureRefreshed performs a synchronous refresh if none has happened yet.
func (h *Hub) EnsureRefreshed() {
	h.mu.RLock()
	done := h.refreshed
	h.mu.RUnlock()
	if !done {
		_ = h.Refresh()
	}
}

// Run drives the sync engine until ctx is cancelled: initial refresh,
// debounced change notifications, 30s poll, SSE stream with reconnect.
func (h *Hub) Run(ctx context.Context) {
	log.Printf("wisp: hub starting")
	_ = h.Refresh()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.notifyCh:
				t := time.NewTimer(150 * time.Millisecond)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			drain:
				for {
					select {
					case <-h.notifyCh:
					default:
						break drain
					}
				}
				if h.OnChange != nil {
					h.OnChange()
				}
			}
		}
	}()

	// Post-write reconcile: coalesce bursts (e.g. All on/off) into one fetch.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.refreshCh:
			}
			t := time.NewTimer(250 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		drainRefresh:
			for {
				select {
				case <-h.refreshCh:
				default:
					break drainRefresh
				}
			}
			_ = h.Refresh()
		}
	}()

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = h.Refresh()
			}
		}
	}()

	backoff := time.Second
	for {
		started := time.Now()
		err := h.client.StreamEvents(ctx, h.ApplyEvent)
		select {
		case <-ctx.Done():
			log.Printf("wisp: hub stopped")
			return
		default:
		}
		h.setConnected(false)
		if err != nil {
			log.Printf("wisp: event stream ended: %v (reconnecting in %s)", err, backoff)
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
		// Reconcile after (re)connect: the stream only buffers briefly.
		_ = h.Refresh()
	}
}

// ApplyEvent merges one SSE batch into local state.
func (h *Hub) ApplyEvent(batch hue.EventBatch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := false
	for _, raw := range batch.Data {
		var head struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &head) != nil {
			continue
		}
		switch head.Type {
		case "light":
			cur, ok := h.lights[head.ID]
			if !ok {
				var l hue.Light
				if json.Unmarshal(raw, &l) == nil {
					h.lights[head.ID] = l
					changed = true
				}
				continue
			}
			// Unmarshal onto the copy: fields present in the event
			// overwrite, absent fields are preserved (partial update).
			if json.Unmarshal(raw, &cur) == nil {
				h.lights[head.ID] = cur
				changed = true
			}
		case "grouped_light":
			cur, ok := h.grouped[head.ID]
			if !ok {
				var g hue.GroupedLight
				if json.Unmarshal(raw, &g) == nil {
					h.grouped[head.ID] = g
					changed = true
				}
				continue
			}
			if json.Unmarshal(raw, &cur) == nil {
				h.grouped[head.ID] = cur
				changed = true
			}
		}
	}
	if changed {
		// notify() is non-blocking; safe under lock.
		select {
		case h.notifyCh <- struct{}{}:
		default:
		}
	}
}

// --- Snapshots ---------------------------------------------------------

func (h *Hub) Rooms() []hue.Room {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]hue.Room, len(h.rooms))
	copy(out, h.rooms)
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

func (h *Hub) Lights() []hue.Light {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]hue.Light, 0, len(h.lights))
	for _, l := range h.lights {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

func (h *Hub) RoomByID(id string) (hue.Room, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, r := range h.rooms {
		if r.ID == id {
			return r, true
		}
	}
	return hue.Room{}, false
}

func (h *Hub) LightByID(id string) (hue.Light, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	l, ok := h.lights[id]
	return l, ok
}

// RoomLights returns the light resources belonging to a room.
// CLIP v2 room children are devices (verified live); resolve each
// device to its light service. Direct light children are also handled.
func (h *Hub) RoomLights(room hue.Room) []hue.Light {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []hue.Light
	seen := map[string]bool{}
	add := func(lightID string) {
		if seen[lightID] {
			return
		}
		if l, ok := h.lights[lightID]; ok {
			seen[lightID] = true
			out = append(out, l)
		}
	}
	for _, c := range room.Children {
		switch c.RType {
		case "light":
			add(c.RID)
		case "device":
			if dev, ok := h.devices[c.RID]; ok {
				for _, svc := range dev.Services {
					if svc.RType == "light" {
						add(svc.RID)
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

// RoomState is a room's effective on/brightness/temp/colour.
type RoomState struct {
	On            bool
	Brightness    float64
	HasBrightness bool
	Mirek         int
	HasTemp       bool
	Color         *hue.Color
}

// StateOf resolves a room's grouped_light state, falling back to
// deriving it from its lights when grouped state is unavailable.
func (h *Hub) StateOf(room hue.Room) RoomState {
	h.mu.RLock()
	g, ok := h.grouped[room.GroupedLightID()]
	h.mu.RUnlock()
	if ok {
		st := RoomState{On: g.On.On, Color: g.Color}
		if g.Dimming != nil {
			st.HasBrightness = true
			st.Brightness = g.Dimming.Brightness
		}
		if g.ColorTemperature != nil && g.ColorTemperature.Mirek > 0 {
			st.HasTemp = true
			st.Mirek = g.ColorTemperature.Mirek
		}
		// Fill any gaps (e.g. mirek=0 in colour mode) from the lights.
		for _, l := range h.RoomLights(room) {
			if !st.HasBrightness && l.Dimming != nil {
				st.HasBrightness = true
				st.Brightness = l.Dimming.Brightness
			}
			if !st.HasTemp && l.ColorTemperature != nil && l.ColorTemperature.Mirek > 0 {
				st.HasTemp = true
				st.Mirek = l.ColorTemperature.Mirek
			}
			if st.Color == nil && l.Color != nil {
				st.Color = l.Color
			}
		}
		return st
	}
	st := RoomState{}
	for _, l := range h.RoomLights(room) {
		if l.On.On {
			st.On = true
		}
		if l.Dimming != nil {
			st.HasBrightness = true
			st.Brightness += l.Dimming.Brightness
		}
		if st.Mirek == 0 && l.ColorTemperature != nil {
			st.HasTemp = true
			st.Mirek = l.ColorTemperature.Mirek
		}
		if st.Color == nil && l.Color != nil {
			st.Color = l.Color
		}
	}
	return st
}

// DefaultRoom returns the configured default room, or the first
// (alphabetically) if none configured/found.
func (h *Hub) DefaultRoom() (hue.Room, bool) {
	rooms := h.Rooms()
	if len(rooms) == 0 {
		return hue.Room{}, false
	}
	h.mu.RLock()
	defID := h.cfg.DefaultRoomID
	h.mu.RUnlock()
	for _, r := range rooms {
		if r.ID == defID {
			return r, true
		}
	}
	return rooms[0], true
}

func (h *Hub) IsFavourite(roomID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, id := range h.cfg.FavouriteRoomIDs {
		if id == roomID {
			return true
		}
	}
	return false
}

func (h *Hub) SetDefaultRoom(roomID string) {
	h.mu.Lock()
	h.cfg.DefaultRoomID = roomID
	cfg := *h.cfg
	h.mu.Unlock()
	_ = store.SaveConfig(&cfg)
	h.notify()
}

func (h *Hub) ToggleFavourite(roomID string) {
	h.mu.Lock()
	found := -1
	for i, id := range h.cfg.FavouriteRoomIDs {
		if id == roomID {
			found = i
		}
	}
	if found >= 0 {
		h.cfg.FavouriteRoomIDs = append(h.cfg.FavouriteRoomIDs[:found], h.cfg.FavouriteRoomIDs[found+1:]...)
	} else {
		h.cfg.FavouriteRoomIDs = append(h.cfg.FavouriteRoomIDs, roomID)
	}
	cfg := *h.cfg
	h.mu.Unlock()
	_ = store.SaveConfig(&cfg)
	h.notify()
}

// --- Control -----------------------------------------------------------

// SetRoom applies a patch to a room's grouped_light. The optimistic
// local update mirrors the patch onto every light in the room (so
// per-light UI values move together with the room), and a coalesced
// re-fetch reconciles with Bridge truth shortly after.
func (h *Hub) SetRoom(roomID string, patch hue.Patch) error {
	room, ok := h.RoomByID(roomID)
	if !ok {
		return errRoomNotFound
	}
	gid := room.GroupedLightID()
	if gid == "" {
		return errRoomNotFound
	}
	if err := h.client.SetGroupedLight(gid, patch); err != nil {
		return err
	}
	roomLights := h.RoomLights(room)
	h.mu.Lock()
	if g, ok := h.grouped[gid]; ok {
		applyPatchToGrouped(&g, patch)
		h.grouped[gid] = g
	}
	for _, rl := range roomLights {
		if cur, ok := h.lights[rl.ID]; ok {
			applyPatchToLight(&cur, filteredPatchForLight(rl, patch))
			h.lights[rl.ID] = cur
		}
	}
	h.mu.Unlock()
	h.notify()
	h.scheduleRefresh()
	return nil
}

// SetLight applies a patch to an individual light.
func (h *Hub) SetLight(lightID string, patch hue.Patch) error {
	if err := h.client.SetLight(lightID, patch); err != nil {
		return err
	}
	h.mu.Lock()
	if l, ok := h.lights[lightID]; ok {
		applyPatchToLight(&l, patch)
		h.lights[lightID] = l
	}
	h.mu.Unlock()
	h.notify()
	// Room (grouped) state is derived by the Bridge: reconcile soon.
	h.scheduleRefresh()
	return nil
}

// ToggleRoom flips a room's power state.
func (h *Hub) ToggleRoom(roomID string) error {
	room, ok := h.RoomByID(roomID)
	if !ok {
		return errRoomNotFound
	}
	return h.SetRoom(roomID, hue.OnPatch(!h.StateOf(room).On))
}

// SetAll turns every room on/off, plus lights that belong to no room.
func (h *Hub) SetAll(on bool) error {
	var firstErr error
	groupedDone := map[string]bool{}
	for _, room := range h.Rooms() {
		gid := room.GroupedLightID()
		if gid == "" || groupedDone[gid] {
			continue
		}
		groupedDone[gid] = true
		if err := h.SetRoom(room.ID, hue.OnPatch(on)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	inRoom := map[string]bool{}
	for _, room := range h.Rooms() {
		for _, l := range h.RoomLights(room) {
			inRoom[l.ID] = true
		}
	}
	for _, l := range h.Lights() {
		if !inRoom[l.ID] {
			if err := h.SetLight(l.ID, hue.OnPatch(on)); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// filteredPatchForLight keeps only the parts of a room patch that a
// given light actually supports (the Bridge likewise ignores the rest).
func filteredPatchForLight(l hue.Light, p hue.Patch) hue.Patch {
	var out hue.Patch
	if p.On != nil {
		out.On = p.On
	}
	if p.Dimming != nil && l.SupportsDimming() {
		out.Dimming = p.Dimming
	}
	if p.ColorTemp != nil && l.SupportsTemp() {
		out.ColorTemp = p.ColorTemp
	}
	if p.Color != nil && l.SupportsColor() {
		out.Color = p.Color
	}
	return out
}

func applyPatchToGrouped(g *hue.GroupedLight, p hue.Patch) {
	if p.On != nil {
		g.On = *p.On
	}
	if p.Dimming != nil {
		d := *p.Dimming
		g.Dimming = &d
	}
	if p.ColorTemp != nil {
		ct := hue.ColorTemperature{Mirek: p.ColorTemp.Mirek}
		if g.ColorTemperature != nil {
			ct.MirekSchema = g.ColorTemperature.MirekSchema
		}
		g.ColorTemperature = &ct
	}
	if p.Color != nil {
		c := *p.Color
		g.Color = &c
	}
}

func applyPatchToLight(l *hue.Light, p hue.Patch) {
	if p.On != nil {
		l.On = *p.On
	}
	if p.Dimming != nil {
		d := *p.Dimming
		l.Dimming = &d
	}
	if p.ColorTemp != nil {
		ct := hue.ColorTemperature{Mirek: p.ColorTemp.Mirek}
		if l.ColorTemperature != nil {
			ct.MirekSchema = l.ColorTemperature.MirekSchema
		}
		l.ColorTemperature = &ct
	}
	if p.Color != nil {
		c := *p.Color
		l.Color = &c
	}
}

type hubError string

func (e hubError) Error() string { return string(e) }

const errRoomNotFound = hubError("room not found")
