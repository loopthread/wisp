package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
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

	mu         sync.RWMutex
	rooms      []hue.Room
	lights     map[string]hue.Light
	devices    map[string]hue.Device
	grouped    map[string]hue.GroupedLight
	roomMaster map[string]RoomMaster
	// pendingLights holds unconfirmed local writes per light; see
	// recordPendingLightLocked.
	pendingLights   map[string]hue.Patch
	reachable       bool
	streamConnected bool
	refreshed       bool
	refreshing      bool
	pendingEvents   []hue.EventBatch
	lastError       string
	cfg             *store.Config
	ctx             context.Context

	notifyCh  chan struct{}
	refreshCh chan struct{} // coalesced post-write reconcile requests
	OnChange  func()        // debounced ~150ms, called after state changes

	refreshMu sync.Mutex
	controlMu sync.Mutex
}

func NewHub(client *hue.Client, cfg *store.Config) *Hub {
	if cfg == nil {
		cfg = &store.Config{}
	}
	return &Hub{
		client:        client,
		lights:        map[string]hue.Light{},
		devices:       map[string]hue.Device{},
		grouped:       map[string]hue.GroupedLight{},
		roomMaster:    map[string]RoomMaster{},
		pendingLights: map[string]hue.Patch{},
		cfg:           cfg.Clone(),
		notifyCh:      make(chan struct{}, 1),
		refreshCh:     make(chan struct{}, 1),
	}
}

func (h *Hub) notify() {
	select {
	case h.notifyCh <- struct{}{}:
	default:
	}
}

// scheduleRefresh queues a coalesced full re-fetch (consumed by Run).
func (h *Hub) scheduleRefresh() {
	select {
	case h.refreshCh <- struct{}{}:
	default:
	}
}

func (h *Hub) context() context.Context {
	h.mu.RLock()
	ctx := h.ctx
	h.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (h *Hub) setStreamConnected(v bool) {
	h.mu.Lock()
	changed := h.streamConnected != v
	h.streamConnected = v
	if v {
		h.lastError = ""
	}
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}

func (h *Hub) setLastError(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	h.lastError = err.Error()
	h.mu.Unlock()
	h.notify()
}

func (h *Hub) LastError() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.lastError
}

// Connected reports whether both Bridge REST and the live event stream are healthy.
func (h *Hub) Connected() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.reachable && h.streamConnected
}

// Refresh fetches a complete Bridge snapshot. Full refreshes are serialized,
// and events received while a fetch is in flight are replayed onto the new snapshot.
func (h *Hub) Refresh() error {
	h.refreshMu.Lock()
	defer h.refreshMu.Unlock()

	h.mu.Lock()
	h.refreshing = true
	h.pendingEvents = nil
	h.mu.Unlock()

	ctx, cancel := context.WithTimeout(h.context(), 45*time.Second)
	defer cancel()

	rooms, roomsErr := h.client.ListRooms(ctx)
	lights, lightsErr := h.client.ListLights(ctx)
	grouped, groupedErr := h.client.ListGroupedLights(ctx)
	devices, devicesErr := h.client.ListDevices(ctx)
	fetchErr := errors.Join(roomsErr, lightsErr, groupedErr, devicesErr)

	h.mu.Lock()
	if fetchErr == nil {
		h.rooms = cloneRooms(rooms)
		previousLights := h.lights
		h.lights = make(map[string]hue.Light, len(lights))
		for _, light := range lights {
			cloned := cloneLight(light)
			if previous, ok := previousLights[light.ID]; ok {
				preserveLastValidTemp(&cloned.ColorTemperature, previous.ColorTemperature)
			}
			h.lights[light.ID] = cloned
		}
		h.devices = make(map[string]hue.Device, len(devices))
		for _, device := range devices {
			h.devices[device.ID] = cloneDevice(device)
		}
		previousGrouped := h.grouped
		h.grouped = make(map[string]hue.GroupedLight, len(grouped))
		for _, group := range grouped {
			cloned := cloneGroupedLight(group)
			if previous, ok := previousGrouped[group.ID]; ok {
				preserveLastValidTemp(&cloned.ColorTemperature, previous.ColorTemperature)
			}
			h.grouped[group.ID] = cloned
		}
		h.reconcilePendingLightsLocked()
		for _, room := range h.rooms {
			h.syncRoomMasterLocked(room)
		}
		h.reachable = true
		h.refreshed = true
		h.lastError = ""
	} else {
		h.reachable = false
		h.lastError = fetchErr.Error()
	}
	h.refreshing = false
	for _, batch := range h.pendingEvents {
		h.applyEventLocked(batch)
	}
	h.pendingEvents = nil
	h.mu.Unlock()

	// Always notify: a failed refresh changes reachable/lastError even when
	// no queued event changed the snapshot, and the window and tray must see
	// the connection loss without waiting for another event.
	h.notify()
	return fetchErr
}

// Run drives the sync engine until ctx is cancelled.
func (h *Hub) Run(ctx context.Context) {
	h.mu.Lock()
	h.ctx = ctx
	h.mu.Unlock()

	log.Printf("wisp: hub starting")
	var wg sync.WaitGroup
	wg.Add(5)

	go func() {
		defer wg.Done()
		_ = h.Refresh()
	}()

	go func() {
		defer wg.Done()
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

	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.notifyCh:
				timer := time.NewTimer(150 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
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

	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.refreshCh:
			}
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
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
		defer wg.Done()
		backoff := time.Second
		for {
			started := time.Now()
			err := h.client.StreamEvents(ctx, h.ApplyEvent, func() {
				h.setStreamConnected(true)
				h.scheduleRefresh()
			})
			select {
			case <-ctx.Done():
				return
			default:
			}
			h.setStreamConnected(false)
			if err != nil {
				log.Printf("wisp: event stream ended: %v (reconnecting in %s)", err, backoff)
				h.setLastError(err)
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
		}
	}()

	<-ctx.Done()
	wg.Wait()
	h.setStreamConnected(false)
	log.Printf("wisp: hub stopped")
}

// ApplyEvent merges one SSE batch into local state.
func (h *Hub) ApplyEvent(batch hue.EventBatch) {
	h.mu.Lock()
	if h.refreshing || !h.refreshed {
		h.pendingEvents = append(h.pendingEvents, batch)
		h.mu.Unlock()
		return
	}
	changed := h.applyEventLocked(batch)
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}

func (h *Hub) applyEventLocked(batch hue.EventBatch) bool {
	changed := false
	needsRefresh := false
	for _, raw := range batch.Data {
		var head struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &head) != nil || head.ID == "" {
			continue
		}
		if batch.Type == "delete" {
			switch head.Type {
			case "light":
				if _, ok := h.lights[head.ID]; ok {
					changed = true
				}
				delete(h.lights, head.ID)
				delete(h.pendingLights, head.ID)
			case "grouped_light":
				if _, ok := h.grouped[head.ID]; ok {
					changed = true
				}
				delete(h.grouped, head.ID)
			case "device":
				if _, ok := h.devices[head.ID]; ok {
					changed = true
				}
				delete(h.devices, head.ID)
				needsRefresh = true
			case "room":
				for i, room := range h.rooms {
					if room.ID == head.ID {
						h.rooms = append(h.rooms[:i], h.rooms[i+1:]...)
						changed = true
						break
					}
				}
				needsRefresh = true
			}
			continue
		}

		switch head.Type {
		case "light":
			cur, ok := h.lights[head.ID]
			if !ok {
				cur = hue.Light{}
			} else {
				cur = cloneLight(cur)
			}
			previous := cloneLight(cur)
			if json.Unmarshal(raw, &cur) == nil {
				preserveLastValidTemp(&cur.ColorTemperature, previous.ColorTemperature)
				h.lights[head.ID] = cur
				if pending, ok := h.pendingLights[head.ID]; ok {
					remaining := pendingAfterLightEvent(cur, pending, raw)
					if patchIsEmpty(remaining) {
						delete(h.pendingLights, head.ID)
					} else {
						h.pendingLights[head.ID] = remaining
					}
				}
				changed = true
				if !ok {
					// A newly added light needs its metadata and
					// capabilities fetched, not just the event fields.
					needsRefresh = true
				}
			}
		case "grouped_light":
			cur, ok := h.grouped[head.ID]
			if !ok {
				cur = hue.GroupedLight{}
			} else {
				cur = cloneGroupedLight(cur)
			}
			previous := cloneGroupedLight(cur)
			if json.Unmarshal(raw, &cur) == nil {
				preserveLastValidTemp(&cur.ColorTemperature, previous.ColorTemperature)
				h.grouped[head.ID] = cur
				changed = true
				if !ok {
					needsRefresh = true
				}
			}
		case "device":
			cur, ok := h.devices[head.ID]
			if !ok {
				cur = hue.Device{}
			} else {
				cur = cloneDevice(cur)
			}
			if json.Unmarshal(raw, &cur) == nil {
				h.devices[head.ID] = cur
				changed = true
				needsRefresh = true
			}
		case "room":
			index := -1
			for i, room := range h.rooms {
				if room.ID == head.ID {
					index = i
					break
				}
			}
			cur := hue.Room{}
			if index >= 0 {
				cur = cloneRoom(h.rooms[index])
			}
			if json.Unmarshal(raw, &cur) == nil {
				if index >= 0 {
					h.rooms[index] = cur
				} else {
					h.rooms = append(h.rooms, cur)
				}
				changed = true
				needsRefresh = true
			}
		}
	}
	if changed {
		for _, room := range h.rooms {
			h.syncRoomMasterLocked(room)
		}
	}
	if needsRefresh {
		h.scheduleRefresh()
	}
	return changed
}

// --- Snapshots ---------------------------------------------------------

type HubSnapshot struct {
	Rooms            []hue.Room
	Lights           map[string]hue.Light
	Devices          map[string]hue.Device
	Grouped          map[string]hue.GroupedLight
	RoomMaster       map[string]RoomMaster
	Connected        bool
	LastError        string
	DefaultRoomID    string
	FavouriteRoomIDs []string
}

// Snapshot returns a coherent deep copy of all state under one lock.
func (h *Hub) Snapshot() HubSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	snapshot := HubSnapshot{
		Rooms:            cloneRooms(h.rooms),
		Lights:           make(map[string]hue.Light, len(h.lights)),
		Devices:          make(map[string]hue.Device, len(h.devices)),
		Grouped:          make(map[string]hue.GroupedLight, len(h.grouped)),
		RoomMaster:       make(map[string]RoomMaster, len(h.roomMaster)),
		Connected:        h.reachable && h.streamConnected,
		LastError:        h.lastError,
		DefaultRoomID:    h.cfg.DefaultRoomID,
		FavouriteRoomIDs: append([]string(nil), h.cfg.FavouriteRoomIDs...),
	}
	for id, light := range h.lights {
		snapshot.Lights[id] = cloneLight(light)
	}
	for id, device := range h.devices {
		snapshot.Devices[id] = cloneDevice(device)
	}
	for id, group := range h.grouped {
		snapshot.Grouped[id] = cloneGroupedLight(group)
	}
	for id, master := range h.roomMaster {
		snapshot.RoomMaster[id] = cloneRoomMaster(master)
	}
	return snapshot
}

func (h *Hub) Rooms() []hue.Room {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := cloneRooms(h.rooms)
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

func (h *Hub) Lights() []hue.Light {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]hue.Light, 0, len(h.lights))
	for _, light := range h.lights {
		out = append(out, cloneLight(light))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

func (h *Hub) RoomByID(id string) (hue.Room, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, room := range h.rooms {
		if room.ID == id {
			return cloneRoom(room), true
		}
	}
	return hue.Room{}, false
}

func (h *Hub) LightByID(id string) (hue.Light, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	light, ok := h.lights[id]
	return cloneLight(light), ok
}

// RoomLights returns the light resources belonging to a room.
func (h *Hub) RoomLights(room hue.Room) []hue.Light {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := h.roomLightsLocked(room)
	for i := range out {
		out[i] = cloneLight(out[i])
	}
	return out
}

func (h *Hub) roomLightsLocked(room hue.Room) []hue.Light {
	var out []hue.Light
	seen := map[string]bool{}
	add := func(lightID string) {
		if seen[lightID] {
			return
		}
		if light, ok := h.lights[lightID]; ok {
			seen[lightID] = true
			out = append(out, light)
		}
	}
	for _, child := range room.Children {
		switch child.RType {
		case "light":
			add(child.RID)
		case "device":
			if device, ok := h.devices[child.RID]; ok {
				for _, service := range device.Services {
					if service.RType == "light" {
						add(service.RID)
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

func snapshotRoomLights(snapshot HubSnapshot, room hue.Room) []hue.Light {
	var out []hue.Light
	seen := map[string]bool{}
	add := func(id string) {
		if seen[id] {
			return
		}
		if light, ok := snapshot.Lights[id]; ok {
			seen[id] = true
			out = append(out, light)
		}
	}
	for _, child := range room.Children {
		switch child.RType {
		case "light":
			add(child.RID)
		case "device":
			for _, service := range snapshot.Devices[child.RID].Services {
				if service.RType == "light" {
					add(service.RID)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

// RoomMaster is the room-level control state shown for a room. The
// Bridge's grouped_light reports aggregates (brightness is the average of
// the on-lights), so adopting it verbatim makes a single-light change drag
// every room control. The master instead follows the member lights only
// while they all agree (a room-wide command or scene); otherwise it is
// updated only by room commands.
type RoomMaster struct {
	Brightness    float64
	HasBrightness bool
	Mirek         int
	HasTemp       bool
	Color         *hue.Color
}

func cloneRoomMaster(m RoomMaster) RoomMaster {
	m.Color = cloneColor(m.Color)
	return m
}

// applyMasterPatchLocked records a room-level command in the room's master
// state so the room controls keep the value the user just chose. Callers
// must hold h.mu.
func (h *Hub) applyMasterPatchLocked(roomID string, patch hue.Patch) {
	master := h.roomMaster[roomID]
	if patch.Dimming != nil {
		master.Brightness, master.HasBrightness = patch.Dimming.Brightness, true
	}
	if patch.ColorTemp != nil {
		master.Mirek, master.HasTemp = patch.ColorTemp.Mirek, true
	}
	if patch.Color != nil {
		color := *patch.Color
		master.Color = &color
	}
	h.roomMaster[roomID] = master
}

// pendingLights holds, per light, the fields of the latest local writes
// (room or single-light) that a Bridge snapshot has not yet confirmed.
// A room command is mirrored onto member lights optimistically, but the
// Bridge member view can lag the grouped change (and a Refresh fetch can
// span a write); installing such a snapshot verbatim regressed untouched
// lights to their pre-command values. Reconciling pending fields over
// each snapshot keeps the user's command visible until the Bridge
// confirms it (snapshot or event agrees) or contradicts it (an event
// reports a different value, e.g. an external change, which wins).
// Callers must hold h.mu for every pendingLights access.

// recordPendingLightLocked merges a completed local write into the
// light's pending patch, superseding earlier fields of the same kind.
// Callers must hold h.mu.
func (h *Hub) recordPendingLightLocked(lightID string, patch hue.Patch) {
	if patchIsEmpty(patch) {
		return
	}
	if h.pendingLights == nil {
		h.pendingLights = map[string]hue.Patch{}
	}
	merged := clonePatch(h.pendingLights[lightID])
	if patch.On != nil {
		on := *patch.On
		merged.On = &on
	}
	if patch.Dimming != nil {
		dimming := *patch.Dimming
		merged.Dimming = &dimming
	}
	if patch.ColorTemp != nil {
		temperature := *patch.ColorTemp
		merged.ColorTemp = &temperature
	}
	if patch.Color != nil {
		color := *patch.Color
		merged.Color = &color
	}
	h.pendingLights[lightID] = merged
}

// reconcilePendingLightsLocked reapplies unconfirmed local writes over
// the just-installed snapshot. Fields the snapshot already agrees with
// are confirmed and dropped; the rest stay pending. Callers must hold
// h.mu.
func (h *Hub) reconcilePendingLightsLocked() {
	for id, pending := range h.pendingLights {
		light, ok := h.lights[id]
		if !ok {
			delete(h.pendingLights, id)
			continue
		}
		remaining := reconcilePatchOnLight(&light, pending)
		h.lights[id] = light
		if patchIsEmpty(remaining) {
			delete(h.pendingLights, id)
		} else {
			h.pendingLights[id] = remaining
		}
	}
}

// reconcilePatchOnLight applies the fields of patch that light does not
// yet agree with and returns the still-unconfirmed remainder.
func reconcilePatchOnLight(light *hue.Light, patch hue.Patch) hue.Patch {
	var remaining hue.Patch
	if patch.On != nil && light.On.On != patch.On.On {
		remaining.On = patch.On
	}
	if patch.Dimming != nil &&
		(light.Dimming == nil || math.Abs(light.Dimming.Brightness-patch.Dimming.Brightness) > 0.5) {
		remaining.Dimming = patch.Dimming
	}
	if patch.ColorTemp != nil &&
		(light.ColorTemperature == nil || light.ColorTemperature.Mirek != patch.ColorTemp.Mirek) {
		remaining.ColorTemp = patch.ColorTemp
	}
	if patch.Color != nil && !colorXYEqual(light.Color, patch.Color) {
		remaining.Color = patch.Color
	}
	applyPatchToLight(light, remaining)
	return remaining
}

func colorXYEqual(a, b *hue.Color) bool {
	if a == nil || b == nil {
		return false
	}
	return math.Abs(a.XY.X-b.XY.X) <= 0.0005 && math.Abs(a.XY.Y-b.XY.Y) <= 0.0005
}

// pendingAfterLightEvent folds one merged light event into the light's
// pending patch. A field present in the event and agreeing with the
// pending value is confirmed and dropped; a present field that disagrees
// means the Bridge moved the light elsewhere (e.g. an external change),
// so the whole pending patch is dropped and the event value stands.
// Fields absent from the event stay pending. light is the post-merge
// state, so present fields hold the event's values.
func pendingAfterLightEvent(light hue.Light, pending hue.Patch, raw json.RawMessage) hue.Patch {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return pending
	}
	remaining := clonePatch(pending)
	if _, present := fields["on"]; present && pending.On != nil {
		if light.On.On != pending.On.On {
			return hue.Patch{}
		}
		remaining.On = nil
	}
	if _, present := fields["dimming"]; present && pending.Dimming != nil {
		if light.Dimming == nil || math.Abs(light.Dimming.Brightness-pending.Dimming.Brightness) > 0.5 {
			return hue.Patch{}
		}
		remaining.Dimming = nil
	}
	if _, present := fields["color_temperature"]; present && pending.ColorTemp != nil {
		if light.ColorTemperature == nil || light.ColorTemperature.Mirek != pending.ColorTemp.Mirek {
			return hue.Patch{}
		}
		remaining.ColorTemp = nil
	}
	if _, present := fields["color"]; present && pending.Color != nil {
		if !colorXYEqual(light.Color, pending.Color) {
			return hue.Patch{}
		}
		remaining.Color = nil
	}
	return remaining
}

func clonePatch(patch hue.Patch) hue.Patch {
	var out hue.Patch
	if patch.On != nil {
		on := *patch.On
		out.On = &on
	}
	if patch.Dimming != nil {
		dimming := *patch.Dimming
		out.Dimming = &dimming
	}
	if patch.ColorTemp != nil {
		temperature := *patch.ColorTemp
		out.ColorTemp = &temperature
	}
	if patch.Color != nil {
		color := *patch.Color
		out.Color = &color
	}
	return out
}

// syncRoomMasterLocked reconciles one room's master controls with the
// current Bridge state. Callers must hold h.mu.
func (h *Hub) syncRoomMasterLocked(room hue.Room) {
	group, ok := h.grouped[room.GroupedLightID()]
	if !ok {
		return
	}
	lights := h.roomLightsLocked(room)
	master, exists := h.roomMaster[room.ID]
	if !exists {
		// Seed from the group so external state is visible on first load.
		if group.Dimming != nil {
			master.Brightness, master.HasBrightness = group.Dimming.Brightness, true
		}
		if group.ColorTemperature != nil && group.ColorTemperature.Mirek > 0 {
			master.Mirek, master.HasTemp = group.ColorTemperature.Mirek, true
		}
		master.Color = cloneColor(group.Color)
		h.roomMaster[room.ID] = master
		return
	}
	if b, ok := commonBrightness(lights); ok {
		master.Brightness, master.HasBrightness = b, true
	}
	if m, ok := commonMirek(lights); ok {
		master.Mirek, master.HasTemp = m, true
	}
	if c, ok := commonColor(lights); ok {
		master.Color = c
	}
	h.roomMaster[room.ID] = master
}

// commonBrightness returns the shared brightness when every dimmable light
// agrees, so a mixed room is never mistaken for a room-wide state.
func commonBrightness(lights []hue.Light) (float64, bool) {
	var value float64
	found := false
	for _, light := range lights {
		if light.Dimming == nil {
			continue
		}
		if !found {
			value, found = light.Dimming.Brightness, true
			continue
		}
		if math.Abs(light.Dimming.Brightness-value) > 0.5 {
			return 0, false
		}
	}
	return value, found
}

func commonMirek(lights []hue.Light) (int, bool) {
	var value int
	found := false
	for _, light := range lights {
		if light.ColorTemperature == nil || light.ColorTemperature.Mirek <= 0 {
			continue
		}
		if !found {
			value, found = light.ColorTemperature.Mirek, true
			continue
		}
		if light.ColorTemperature.Mirek != value {
			return 0, false
		}
	}
	return value, found
}

func commonColor(lights []hue.Light) (*hue.Color, bool) {
	var value *hue.Color
	for _, light := range lights {
		if light.Color == nil {
			continue
		}
		if value == nil {
			value = cloneColor(light.Color)
			continue
		}
		if value.GamutType != light.Color.GamutType ||
			math.Abs(value.XY.X-light.Color.XY.X) > 0.0005 ||
			math.Abs(value.XY.Y-light.Color.XY.Y) > 0.0005 {
			return nil, false
		}
	}
	return value, value != nil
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

// StateOf resolves a room's grouped_light state, falling back to deriving it from its lights.
func (h *Hub) StateOf(room hue.Room) RoomState {
	return stateOfSnapshot(h.Snapshot(), room)
}

func stateOfSnapshot(snapshot HubSnapshot, room hue.Room) RoomState {
	lights := snapshotRoomLights(snapshot, room)
	if group, ok := snapshot.Grouped[room.GroupedLightID()]; ok {
		state := RoomState{On: group.On.On}
		if master, ok := snapshot.RoomMaster[room.ID]; ok {
			state.Brightness, state.HasBrightness = master.Brightness, master.HasBrightness
			state.Mirek, state.HasTemp = master.Mirek, master.HasTemp
			state.Color = cloneColor(master.Color)
		} else {
			state.Color = cloneColor(group.Color)
		}
		if !state.HasBrightness && group.Dimming != nil {
			state.HasBrightness = true
			state.Brightness = group.Dimming.Brightness
		}
		if !state.HasTemp && group.ColorTemperature != nil && group.ColorTemperature.Mirek > 0 {
			state.HasTemp = true
			state.Mirek = group.ColorTemperature.Mirek
		}
		for _, light := range lights {
			if !state.HasBrightness && light.Dimming != nil {
				state.HasBrightness = true
				state.Brightness = light.Dimming.Brightness
			}
			if !state.HasTemp && light.ColorTemperature != nil && light.ColorTemperature.Mirek > 0 {
				state.HasTemp = true
				state.Mirek = light.ColorTemperature.Mirek
			}
			if state.Color == nil && light.Color != nil {
				state.Color = cloneColor(light.Color)
			}
		}
		return state
	}

	state := RoomState{}
	var brightnessTotal float64
	var brightnessCount int
	for _, light := range lights {
		state.On = state.On || light.On.On
		if light.Dimming != nil {
			brightnessTotal += light.Dimming.Brightness
			brightnessCount++
		}
		if !state.HasTemp && light.ColorTemperature != nil && light.ColorTemperature.Mirek > 0 {
			state.HasTemp = true
			state.Mirek = light.ColorTemperature.Mirek
		}
		if state.Color == nil && light.Color != nil {
			state.Color = cloneColor(light.Color)
		}
	}
	if brightnessCount > 0 {
		state.HasBrightness = true
		state.Brightness = brightnessTotal / float64(brightnessCount)
	}
	return state
}

// DefaultRoom returns the configured default room, or the first alphabetically.
func (h *Hub) DefaultRoom() (hue.Room, bool) {
	rooms := h.Rooms()
	if len(rooms) == 0 {
		return hue.Room{}, false
	}
	h.mu.RLock()
	defaultID := h.cfg.DefaultRoomID
	h.mu.RUnlock()
	for _, room := range rooms {
		if room.ID == defaultID {
			return room, true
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

func (h *Hub) SetDefaultRoom(roomID string) error {
	if _, ok := h.RoomByID(roomID); !ok {
		return errRoomNotFound
	}
	if err := store.UpdateConfig(func(cfg *store.Config) error {
		cfg.DefaultRoomID = roomID
		return nil
	}); err != nil {
		return err
	}
	h.mu.Lock()
	h.cfg.DefaultRoomID = roomID
	h.mu.Unlock()
	h.notify()
	return nil
}

func (h *Hub) ToggleFavourite(roomID string) error {
	if _, ok := h.RoomByID(roomID); !ok {
		return errRoomNotFound
	}
	if err := store.UpdateConfig(func(cfg *store.Config) error {
		found := -1
		for i, id := range cfg.FavouriteRoomIDs {
			if id == roomID {
				found = i
				break
			}
		}
		if found >= 0 {
			cfg.FavouriteRoomIDs = append(cfg.FavouriteRoomIDs[:found], cfg.FavouriteRoomIDs[found+1:]...)
		} else {
			cfg.FavouriteRoomIDs = append(cfg.FavouriteRoomIDs, roomID)
		}
		return nil
	}); err != nil {
		return err
	}
	h.mu.Lock()
	found := -1
	for i, id := range h.cfg.FavouriteRoomIDs {
		if id == roomID {
			found = i
			break
		}
	}
	if found >= 0 {
		h.cfg.FavouriteRoomIDs = append(h.cfg.FavouriteRoomIDs[:found], h.cfg.FavouriteRoomIDs[found+1:]...)
	} else {
		h.cfg.FavouriteRoomIDs = append(h.cfg.FavouriteRoomIDs, roomID)
	}
	h.mu.Unlock()
	h.notify()
	return nil
}

// --- Control -----------------------------------------------------------

// SetRoom applies a patch to a room's grouped_light, or fans out to member
// lights when the room has no grouped-light service.
func (h *Hub) SetRoom(roomID string, patch hue.Patch) error {
	h.controlMu.Lock()
	defer h.controlMu.Unlock()
	ctx, cancel := context.WithTimeout(h.context(), 15*time.Second)
	defer cancel()
	return h.setRoom(ctx, roomID, patch)
}

func (h *Hub) setRoom(ctx context.Context, roomID string, patch hue.Patch) error {
	room, ok := h.RoomByID(roomID)
	if !ok {
		return errRoomNotFound
	}
	groupID := room.GroupedLightID()
	if groupID == "" {
		lights := h.RoomLights(room)
		if len(lights) == 0 {
			return fmt.Errorf("room %s has no controllable lights", roomID)
		}
		var errs []error
		sent := 0
		for _, light := range lights {
			filtered := filteredPatchForLight(light, patch)
			if patchIsEmpty(filtered) {
				// The light supports none of the requested fields; an empty
				// PUT would only provoke a Bridge error.
				continue
			}
			sent++
			if err := h.setLight(ctx, light.ID, filtered); err != nil {
				errs = append(errs, err)
			}
		}
		if sent == 0 {
			return fmt.Errorf("room %s has no lights that support this change", roomID)
		}
		h.mu.Lock()
		h.applyMasterPatchLocked(roomID, patch)
		h.mu.Unlock()
		return errors.Join(errs...)
	}
	if err := h.client.SetGroupedLight(ctx, groupID, patch); err != nil {
		return err
	}

	roomLights := h.RoomLights(room)
	h.mu.Lock()
	if group, ok := h.grouped[groupID]; ok {
		applyPatchToGrouped(&group, patch)
		h.grouped[groupID] = group
	}
	for _, roomLight := range roomLights {
		if current, ok := h.lights[roomLight.ID]; ok {
			filtered := filteredPatchForLight(roomLight, patch)
			applyPatchToLight(&current, filtered)
			h.lights[roomLight.ID] = current
			h.recordPendingLightLocked(roomLight.ID, filtered)
		}
	}
	h.applyMasterPatchLocked(roomID, patch)
	h.mu.Unlock()
	h.notify()
	h.scheduleRefresh()
	return nil
}

// SetLight applies a patch to an individual light.
func (h *Hub) SetLight(lightID string, patch hue.Patch) error {
	h.controlMu.Lock()
	defer h.controlMu.Unlock()
	ctx, cancel := context.WithTimeout(h.context(), 15*time.Second)
	defer cancel()
	return h.setLight(ctx, lightID, patch)
}

func (h *Hub) setLight(ctx context.Context, lightID string, patch hue.Patch) error {
	if err := h.client.SetLight(ctx, lightID, patch); err != nil {
		return err
	}
	h.mu.Lock()
	if light, ok := h.lights[lightID]; ok {
		applyPatchToLight(&light, patch)
		h.lights[lightID] = light
		h.recordPendingLightLocked(lightID, patch)
	}
	h.mu.Unlock()
	h.notify()
	h.scheduleRefresh()
	return nil
}

// ToggleRoom flips a room's power state atomically with respect to other commands.
func (h *Hub) ToggleRoom(roomID string) error {
	h.controlMu.Lock()
	defer h.controlMu.Unlock()
	room, ok := h.RoomByID(roomID)
	if !ok {
		return errRoomNotFound
	}
	ctx, cancel := context.WithTimeout(h.context(), 15*time.Second)
	defer cancel()
	return h.setRoom(ctx, roomID, hue.OnPatch(!h.StateOf(room).On))
}

// SetAll turns every room and every otherwise-unhandled light on or off.
func (h *Hub) SetAll(on bool) error {
	h.controlMu.Lock()
	defer h.controlMu.Unlock()
	ctx, cancel := context.WithTimeout(h.context(), 30*time.Second)
	defer cancel()

	snapshot := h.Snapshot()
	handled := map[string]bool{}
	var errs []error
	for _, room := range snapshot.Rooms {
		if err := h.setRoom(ctx, room.ID, hue.OnPatch(on)); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, light := range snapshotRoomLights(snapshot, room) {
			handled[light.ID] = true
		}
	}
	for _, light := range snapshot.Lights {
		if !handled[light.ID] {
			if err := h.setLight(ctx, light.ID, hue.OnPatch(on)); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// filteredPatchForLight keeps only the parts of a room patch that a
// given light actually supports.
func filteredPatchForLight(light hue.Light, patch hue.Patch) hue.Patch {
	var out hue.Patch
	if patch.On != nil {
		out.On = patch.On
	}
	if patch.Dimming != nil && light.SupportsDimming() {
		out.Dimming = patch.Dimming
	}
	if patch.ColorTemp != nil && light.SupportsTemp() {
		out.ColorTemp = patch.ColorTemp
	}
	if patch.Color != nil && light.SupportsColor() {
		out.Color = patch.Color
	}
	return out
}

func patchIsEmpty(patch hue.Patch) bool {
	return patch.On == nil && patch.Dimming == nil && patch.ColorTemp == nil && patch.Color == nil
}

func applyPatchToGrouped(group *hue.GroupedLight, patch hue.Patch) {
	if patch.On != nil {
		group.On = *patch.On
	}
	if patch.Dimming != nil {
		dimming := *patch.Dimming
		group.Dimming = &dimming
	}
	if patch.ColorTemp != nil {
		temperature := hue.ColorTemperature{Mirek: patch.ColorTemp.Mirek}
		if group.ColorTemperature != nil {
			temperature.MirekSchema = cloneMirekSchema(group.ColorTemperature.MirekSchema)
		}
		group.ColorTemperature = &temperature
	}
	if patch.Color != nil {
		color := *patch.Color
		group.Color = &color
	}
}

func applyPatchToLight(light *hue.Light, patch hue.Patch) {
	if patch.On != nil {
		light.On = *patch.On
	}
	if patch.Dimming != nil {
		dimming := *patch.Dimming
		light.Dimming = &dimming
	}
	if patch.ColorTemp != nil {
		temperature := hue.ColorTemperature{Mirek: patch.ColorTemp.Mirek}
		if light.ColorTemperature != nil {
			temperature.MirekSchema = cloneMirekSchema(light.ColorTemperature.MirekSchema)
		}
		light.ColorTemperature = &temperature
	}
	if patch.Color != nil {
		color := *patch.Color
		light.Color = &color
	}
}

func cloneRooms(rooms []hue.Room) []hue.Room {
	out := make([]hue.Room, len(rooms))
	for i, room := range rooms {
		out[i] = cloneRoom(room)
	}
	return out
}

func cloneRoom(room hue.Room) hue.Room {
	room.Children = append([]hue.ResourceRef(nil), room.Children...)
	room.Services = append([]hue.ResourceRef(nil), room.Services...)
	return room
}

func cloneDevice(device hue.Device) hue.Device {
	device.Services = append([]hue.ResourceRef(nil), device.Services...)
	return device
}

func cloneLight(light hue.Light) hue.Light {
	if light.Dimming != nil {
		dimming := *light.Dimming
		light.Dimming = &dimming
	}
	if light.ColorTemperature != nil {
		temperature := *light.ColorTemperature
		temperature.MirekSchema = cloneMirekSchema(light.ColorTemperature.MirekSchema)
		light.ColorTemperature = &temperature
	}
	light.Color = cloneColor(light.Color)
	return light
}

func cloneGroupedLight(group hue.GroupedLight) hue.GroupedLight {
	if group.Dimming != nil {
		dimming := *group.Dimming
		group.Dimming = &dimming
	}
	if group.ColorTemperature != nil {
		temperature := *group.ColorTemperature
		temperature.MirekSchema = cloneMirekSchema(group.ColorTemperature.MirekSchema)
		group.ColorTemperature = &temperature
	}
	group.Color = cloneColor(group.Color)
	return group
}

// preserveLastValidTemp keeps a resource's last valid colour
// temperature (and schema) when a newer snapshot or event reports none.
// The Bridge reports mirek as null/0 whenever a light is in colour
// (xy) mode instead of colour-temperature mode, even though the light
// remains temperature-capable; adopting that verbatim made the
// per-light temperature control vanish after a refresh. A valid new
// mirek always wins, and a missing schema is borrowed from the
// previous report.
func preserveLastValidTemp(current **hue.ColorTemperature, previous *hue.ColorTemperature) {
	if *current != nil && (*current).Mirek > 0 {
		if (*current).MirekSchema == nil && previous != nil {
			(*current).MirekSchema = cloneMirekSchema(previous.MirekSchema)
		}
		return
	}
	if previous == nil || previous.Mirek <= 0 {
		return
	}
	preserved := cloneColorTemperature(previous)
	if *current != nil && (*current).MirekSchema != nil {
		preserved.MirekSchema = cloneMirekSchema((*current).MirekSchema)
	}
	*current = preserved
}

func cloneColorTemperature(temperature *hue.ColorTemperature) *hue.ColorTemperature {
	if temperature == nil {
		return nil
	}
	copy := *temperature
	copy.MirekSchema = cloneMirekSchema(temperature.MirekSchema)
	return &copy
}

func cloneMirekSchema(schema *hue.MirekSchema) *hue.MirekSchema {
	if schema == nil {
		return nil
	}
	copy := *schema
	return &copy
}

func cloneColor(color *hue.Color) *hue.Color {
	if color == nil {
		return nil
	}
	copy := *color
	return &copy
}

type hubError string

func (e hubError) Error() string { return string(e) }

const errRoomNotFound = hubError("room not found")
