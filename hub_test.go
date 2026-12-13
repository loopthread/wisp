package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wisp/internal/hue"
	"wisp/internal/store"
)

type fakeServer struct {
	t    *testing.T
	puts []string // "path body"
}

func (f *fakeServer) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/room"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"room-1","type":"room","metadata":{"name":"Living Room"},
			"children":[{"rid":"dev-1","rtype":"device"}],
			"services":[{"rid":"grp-1","rtype":"grouped_light"}]}]}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/device"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"dev-1","type":"device",
			"services":[{"rid":"light-1","rtype":"light"}]}]}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/light"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"light-1","type":"light","metadata":{"name":"Ceiling"},
			"on":{"on":true},"dimming":{"brightness":80}}]}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/grouped_light"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"grp-1","type":"grouped_light","on":{"on":true},
			"dimming":{"brightness":80}}]}`))
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.puts = append(f.puts, r.URL.Path+" "+string(body))
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestHub(t *testing.T) (*Hub, *fakeServer) {
	t.Helper()
	f := &fakeServer{t: t}
	srv := httptest.NewTLSServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "https://")
	return NewHub(hue.NewClient(host, "k", hue.CertificateFingerprint(srv.Certificate())), &store.Config{}), f
}

func TestHubRefreshAndToggleRoom(t *testing.T) {
	hub, f := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	rooms := hub.Rooms()
	if len(rooms) != 1 || rooms[0].Metadata.Name != "Living Room" {
		t.Fatalf("rooms: %+v", rooms)
	}
	if got := hub.RoomLights(rooms[0]); len(got) != 1 || got[0].ID != "light-1" {
		t.Fatalf("RoomLights should resolve device->light, got %+v", got)
	}
	if st := hub.StateOf(rooms[0]); !st.On || !st.HasBrightness || st.Brightness != 80 {
		t.Fatalf("state: %+v", st)
	}
	if err := hub.ToggleRoom(rooms[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(f.puts) != 1 || !strings.Contains(f.puts[0], "/grouped_light/grp-1") || !strings.Contains(f.puts[0], `"on":false`) {
		t.Fatalf("toggle should PUT on:false to grouped_light, got %v", f.puts)
	}
	if hub.StateOf(rooms[0]).On {
		t.Error("optimistic local state should now be off")
	}
}

func TestHubApplyEventMergesLight(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","on":{"on":false}}`)}})
	l, ok := hub.LightByID("light-1")
	if !ok {
		t.Fatal("light missing")
	}
	if l.On.On {
		t.Error("event should have turned light off")
	}
	if l.Dimming == nil || l.Dimming.Brightness != 80 {
		t.Error("dimming should be preserved by partial merge")
	}
}

// Regression: a room-level brightness/colour change must move the
// per-light values too (previously only grouped_light was updated
// locally, so light rows stayed stale until the next poll).
func TestSetRoomMirrorsToLightsAndSchedulesRefresh(t *testing.T) {
	hub, f := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	room := hub.Rooms()[0]

	if err := hub.SetRoom(room.ID, hue.BrightnessPatch(50)); err != nil {
		t.Fatal(err)
	}
	if len(f.puts) != 1 || !strings.Contains(f.puts[0], `"brightness":50`) {
		t.Fatalf("expected grouped brightness PUT, got %v", f.puts)
	}
	if l, ok := hub.LightByID("light-1"); !ok || l.Dimming == nil || l.Dimming.Brightness != 50 {
		t.Fatalf("light should mirror room brightness 50, got %+v", l.Dimming)
	}
	if st := hub.StateOf(room); st.Brightness != 50 {
		t.Fatalf("room master should be 50 after a room command, got %+v", st)
	}
	select {
	case <-hub.refreshCh:
	default:
		t.Error("SetRoom should schedule a reconcile refresh")
	}

	// On/off mirror too.
	if err := hub.SetRoom(room.ID, hue.OnPatch(false)); err != nil {
		t.Fatal(err)
	}
	if l, _ := hub.LightByID("light-1"); l.On.On {
		t.Error("light should mirror room off")
	}
	<-hub.refreshCh // drain

	// A single-light write also schedules grouped reconcile.
	if err := hub.SetLight("light-1", hue.OnPatch(true)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hub.refreshCh:
	default:
		t.Error("SetLight should schedule a reconcile refresh")
	}
}

func TestFilteredPatchForLightCapabilities(t *testing.T) {
	patch := hue.BrightnessPatch(42)
	on := hue.OnPatch(true)
	patch.On = on.On

	plain := hue.Light{} // on/off only
	got := filteredPatchForLight(plain, patch)
	if got.Dimming != nil {
		t.Error("on/off-only light must not receive dimming")
	}
	if got.On == nil || !got.On.On {
		t.Error("on/off-only light should still receive on/off")
	}

	dimmable := hue.Light{Dimming: &hue.Dimming{}}
	if got := filteredPatchForLight(dimmable, patch); got.Dimming == nil || got.Dimming.Brightness != 42 {
		t.Errorf("dimmable light should receive brightness, got %+v", got.Dimming)
	}
}

func TestApplyEventDeleteRemovesLight(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.ApplyEvent(hue.EventBatch{Type: "delete", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light"}`),
	}})
	if _, ok := hub.LightByID("light-1"); ok {
		t.Fatal("deleted light is still present")
	}
}

func TestSnapshotAndGettersDoNotAliasNestedState(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	light, _ := hub.LightByID("light-1")
	light.Dimming.Brightness = 1
	again, _ := hub.LightByID("light-1")
	if again.Dimming.Brightness != 80 {
		t.Fatalf("getter exposed internal state: %+v", again.Dimming)
	}

	snapshot := hub.Snapshot()
	copied := snapshot.Lights["light-1"]
	copied.Dimming.Brightness = 2
	again, _ = hub.LightByID("light-1")
	if again.Dimming.Brightness != 80 {
		t.Fatalf("snapshot exposed internal state: %+v", again.Dimming)
	}
}

func TestFallbackRoomBrightnessUsesAverage(t *testing.T) {
	hub := NewHub(nil, &store.Config{})
	hub.rooms = []hue.Room{{
		ID: "room-1",
		Children: []hue.ResourceRef{
			{RID: "light-1", RType: "light"},
			{RID: "light-2", RType: "light"},
		},
	}}
	hub.lights = map[string]hue.Light{
		"light-1": {ID: "light-1", Dimming: &hue.Dimming{Brightness: 50}},
		"light-2": {ID: "light-2", Dimming: &hue.Dimming{Brightness: 30}},
	}
	state := hub.StateOf(hub.rooms[0])
	if !state.HasBrightness || state.Brightness != 40 {
		t.Fatalf("fallback brightness = %+v, want average 40", state)
	}
}

func TestRefreshFailureNotifiesConnectionLoss(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "bridge unavailable", http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/room"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/grouped_light"), strings.HasSuffix(r.URL.Path, "/device"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	hub := NewHub(hue.NewClient(strings.TrimPrefix(server.URL, "https://"), "k", hue.CertificateFingerprint(server.Certificate())), &store.Config{})
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.setStreamConnected(true)
drain:
	for {
		select {
		case <-hub.notifyCh: // drain successful-refresh and connect notifications
		default:
			break drain
		}
	}

	fail.Store(true)
	if err := hub.Refresh(); err == nil {
		t.Fatal("expected the refresh to fail")
	}
	select {
	case <-hub.notifyCh:
	default:
		t.Fatal("a failed refresh should notify the tray and window")
	}
	if hub.Connected() {
		t.Fatal("a failed refresh should mark the bridge unreachable")
	}
}

func TestRefreshReplaysEventsReceivedDuringFetch(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/room"):
			once.Do(func() { close(started) })
			<-release
			_, _ = w.Write([]byte(`{"errors":[],"data":[{"id":"room-1","type":"room","children":[{"rid":"light-1","rtype":"light"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{"id":"light-1","type":"light","on":{"on":true},"dimming":{"brightness":80}}]}`))
		case strings.HasSuffix(r.URL.Path, "/grouped_light"), strings.HasSuffix(r.URL.Path, "/device"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	hub := NewHub(hue.NewClient(strings.TrimPrefix(server.URL, "https://"), "k", hue.CertificateFingerprint(server.Certificate())), &store.Config{})
	done := make(chan error, 1)
	go func() { done <- hub.Refresh() }()
	<-started
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","on":{"on":false}}`),
	}})
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	light, _ := hub.LightByID("light-1")
	if light.On.On {
		t.Fatal("event received during refresh was overwritten by the snapshot")
	}
	if light.Dimming == nil || light.Dimming.Brightness != 80 {
		t.Fatalf("event merge lost snapshot fields: %+v", light)
	}
}

func TestSetRoomFanOutSkipsUnsupportedLights(t *testing.T) {
	var puts []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			puts = append(puts, r.URL.Path+" "+string(body))
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/room"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{"id":"room-1","type":"room","children":[
				{"rid":"light-1","rtype":"light"},{"rid":"light-2","rtype":"light"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[
				{"id":"light-1","type":"light","on":{"on":true},"dimming":{"brightness":80}},
				{"id":"light-2","type":"light","on":{"on":true}}]}`))
		case strings.HasSuffix(r.URL.Path, "/grouped_light"), strings.HasSuffix(r.URL.Path, "/device"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	hub := NewHub(hue.NewClient(strings.TrimPrefix(server.URL, "https://"), "k", hue.CertificateFingerprint(server.Certificate())), &store.Config{})
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := hub.SetRoom("room-1", hue.BrightnessPatch(40)); err != nil {
		t.Fatal(err)
	}
	if len(puts) != 1 || !strings.Contains(puts[0], "/light/light-1") || !strings.Contains(puts[0], `"brightness":40`) {
		t.Fatalf("only the dimmable light should receive the patch, got %v", puts)
	}
}

func TestApplyEventNewLightSchedulesRefresh(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-new","type":"light","on":{"on":true}}`),
	}})
	select {
	case <-hub.refreshCh:
	default:
		t.Error("a newly seen light should schedule a full refresh")
	}
}

func TestApplyEventNewGroupedLightSchedulesRefresh(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"grp-new","type":"grouped_light","on":{"on":true}}`),
	}})
	select {
	case <-hub.refreshCh:
	default:
		t.Error("a newly seen grouped_light should schedule a full refresh")
	}
}

func TestSetAllFansOutRoomWithoutGroupedLight(t *testing.T) {
	var putPath string
	var putBody string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			putPath = r.URL.Path
			body, _ := io.ReadAll(r.Body)
			putBody = string(body)
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/room"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{"id":"room-1","type":"room","children":[{"rid":"light-1","rtype":"light"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{"id":"light-1","type":"light","on":{"on":true}}]}`))
		case strings.HasSuffix(r.URL.Path, "/grouped_light"), strings.HasSuffix(r.URL.Path, "/device"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	hub := NewHub(hue.NewClient(strings.TrimPrefix(server.URL, "https://"), "k", hue.CertificateFingerprint(server.Certificate())), &store.Config{})
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := hub.SetAll(false); err != nil {
		t.Fatal(err)
	}
	if putPath != "/clip/v2/resource/light/light-1" || !strings.Contains(putBody, `"on":false`) {
		t.Fatalf("SetAll did not fan out: %s %s", putPath, putBody)
	}
}

func TestLightChangeDoesNotMoveRoomMaster(t *testing.T) {
	hub := NewHub(nil, &store.Config{})
	hub.rooms = []hue.Room{{
		ID:       "room-1",
		Services: []hue.ResourceRef{{RID: "grp-1", RType: "grouped_light"}},
		Children: []hue.ResourceRef{
			{RID: "light-1", RType: "light"},
			{RID: "light-2", RType: "light"},
		},
	}}
	hub.grouped = map[string]hue.GroupedLight{
		"grp-1": {ID: "grp-1", On: hue.OnOff{On: true}, Dimming: &hue.Dimming{Brightness: 80}},
	}
	hub.lights = map[string]hue.Light{
		"light-1": {ID: "light-1", Dimming: &hue.Dimming{Brightness: 80}},
		"light-2": {ID: "light-2", Dimming: &hue.Dimming{Brightness: 80}},
	}
	hub.refreshed = true
	hub.mu.Lock()
	hub.syncRoomMasterLocked(hub.rooms[0])
	hub.mu.Unlock()

	room := hub.rooms[0]
	// The Bridge aggregates grouped_light from its member lights, so a
	// single-light change arrives with both a light and a group event.
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","dimming":{"brightness":20}}`),
		json.RawMessage(`{"id":"grp-1","type":"grouped_light","dimming":{"brightness":50}}`),
	}})
	if got := hub.StateOf(room).Brightness; got != 80 {
		t.Errorf("single-light change moved room master to %v, want 80", got)
	}
	if light, _ := hub.LightByID("light-1"); light.Dimming == nil || light.Dimming.Brightness != 20 {
		t.Errorf("light-1 should be 20, got %+v", light.Dimming)
	}
	if light, _ := hub.LightByID("light-2"); light.Dimming == nil || light.Dimming.Brightness != 80 {
		t.Errorf("light-2 must be untouched, got %+v", light.Dimming)
	}

	// A genuinely room-wide change (every light agrees) moves the master.
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","dimming":{"brightness":20}}`),
		json.RawMessage(`{"id":"light-2","type":"light","dimming":{"brightness":20}}`),
		json.RawMessage(`{"id":"grp-1","type":"grouped_light","dimming":{"brightness":20}}`),
	}})
	if got := hub.StateOf(room).Brightness; got != 20 {
		t.Errorf("room-wide change should move master to 20, got %v", got)
	}
}

// statefulBridge is a fake Hue Bridge with two lights in one room.
// A grouped_light PUT updates only the grouped view: member light
// resources keep their old brightness until setMember simulates the
// Bridge/Zigbee propagation catching up. A direct light PUT updates
// that member immediately.
type statefulBridge struct {
	mu                sync.Mutex
	groupedBrightness float64
	members           map[string]float64
	lightGate         chan struct{}
	lightStarted      chan struct{}
	startOnce         sync.Once
}

func newStatefulBridge() *statefulBridge {
	return &statefulBridge{
		groupedBrightness: 80,
		members:           map[string]float64{"light-1": 80, "light-2": 80},
	}
}

func (b *statefulBridge) setMember(id string, brightness float64) {
	b.mu.Lock()
	b.members[id] = brightness
	b.mu.Unlock()
}

func (b *statefulBridge) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/room"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"room-1","type":"room","metadata":{"name":"Living Room"},
			"children":[{"rid":"dev-1","rtype":"device"}],
			"services":[{"rid":"grp-1","rtype":"grouped_light"}]}]}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/device"):
		_, _ = w.Write([]byte(`{"errors":[],"data":[{
			"id":"dev-1","type":"device",
			"services":[{"rid":"light-1","rtype":"light"},{"rid":"light-2","rtype":"light"}]}]}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/light"):
		if b.lightGate != nil {
			b.startOnce.Do(func() { close(b.lightStarted) })
			<-b.lightGate
		}
		b.mu.Lock()
		l1, l2 := b.members["light-1"], b.members["light-2"]
		b.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"errors":[],"data":[`+
			`{"id":"light-1","type":"light","metadata":{"name":"Ceiling"},"on":{"on":true},"dimming":{"brightness":%g}},`+
			`{"id":"light-2","type":"light","metadata":{"name":"Lamp"},"on":{"on":true},"dimming":{"brightness":%g}}]}`, l1, l2)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/grouped_light"):
		b.mu.Lock()
		grouped := b.groupedBrightness
		b.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"errors":[],"data":[{
			"id":"grp-1","type":"grouped_light","on":{"on":true},
			"dimming":{"brightness":%g}}]}`, grouped)
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		var patch hue.Patch
		if err := json.Unmarshal(body, &patch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b.mu.Lock()
		if strings.Contains(r.URL.Path, "/grouped_light/") && patch.Dimming != nil {
			b.groupedBrightness = patch.Dimming.Brightness
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/clip/v2/resource/light/"); ok && patch.Dimming != nil {
			b.members[id] = patch.Dimming.Brightness
		}
		b.mu.Unlock()
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newStatefulTestHub(t *testing.T, bridge *statefulBridge) *Hub {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(bridge.handler))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "https://")
	return NewHub(hue.NewClient(host, "k", hue.CertificateFingerprint(srv.Certificate())), &store.Config{})
}

func lightBrightness(t *testing.T, hub *Hub, id string) float64 {
	t.Helper()
	light, ok := hub.LightByID(id)
	if !ok || light.Dimming == nil {
		t.Fatalf("light %s missing dimming: %+v", id, light)
	}
	return light.Dimming.Brightness
}

func hasPendingLight(hub *Hub, id string) bool {
	hub.mu.RLock()
	defer hub.mu.RUnlock()
	_, ok := hub.pendingLights[id]
	return ok
}

// Regression: after a room brightness change, adjusting one light must
// not reset the other lights to their pre-room-change brightness when
// the post-write Refresh returns a member snapshot that does not yet
// reflect the room change.
func TestRoomChangeSurvivesRefreshAndSingleLightChange(t *testing.T) {
	bridge := newStatefulBridge()
	hub := newStatefulTestHub(t, bridge)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	room := hub.Rooms()[0]

	if err := hub.SetRoom(room.ID, hue.BrightnessPatch(50)); err != nil {
		t.Fatal(err)
	}
	// Post-write reconcile while the Bridge member view still lags.
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := lightBrightness(t, hub, "light-2"); got != 50 {
		t.Fatalf("refresh after room change regressed light-2 to %v, want 50", got)
	}
	if got := hub.StateOf(room).Brightness; got != 50 {
		t.Fatalf("refresh after room change regressed room master to %v, want 50", got)
	}

	if err := hub.SetLight("light-1", hue.BrightnessPatch(20)); err != nil {
		t.Fatal(err)
	}
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := lightBrightness(t, hub, "light-1"); got != 20 {
		t.Errorf("light-1 = %v, want 20", got)
	}
	if got := lightBrightness(t, hub, "light-2"); got != 50 {
		t.Errorf("single-light change reset light-2 to %v, want 50 (pre-room value was 80)", got)
	}
	if got := hub.StateOf(room).Brightness; got != 50 {
		t.Errorf("room master = %v, want 50", got)
	}

	// Once the Bridge member view confirms the room value, the pending
	// write clears and later snapshots stand on their own.
	bridge.setMember("light-2", 50)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := lightBrightness(t, hub, "light-2"); got != 50 {
		t.Fatalf("confirmed light-2 = %v, want 50", got)
	}
	if hasPendingLight(hub, "light-2") {
		t.Error("confirmed room write should clear the pending light-2 patch")
	}

	// An external change reported over the event stream contradicts a
	// pending local write: the Bridge report wins and clears it, so a
	// later refresh cannot resurrect the local value.
	if err := hub.SetLight("light-2", hue.BrightnessPatch(70)); err != nil {
		t.Fatal(err)
	}
	bridge.setMember("light-2", 30)
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-2","type":"light","dimming":{"brightness":30}}`),
	}})
	if got := lightBrightness(t, hub, "light-2"); got != 30 {
		t.Errorf("external event light-2 = %v, want 30", got)
	}
	if hasPendingLight(hub, "light-2") {
		t.Error("contradicting event should clear the pending light-2 patch")
	}
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := lightBrightness(t, hub, "light-2"); got != 30 {
		t.Errorf("refresh after external event light-2 = %v, want 30", got)
	}
}

// A Refresh whose fetch spans a room write must not install its older
// snapshot over the write when it completes.
func TestRefreshSpanningRoomWriteDoesNotRegressLights(t *testing.T) {
	bridge := newStatefulBridge()
	hub := newStatefulTestHub(t, bridge)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	room := hub.Rooms()[0]

	bridge.lightGate = make(chan struct{})
	bridge.lightStarted = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- hub.Refresh() }()
	<-bridge.lightStarted

	if err := hub.SetRoom(room.ID, hue.BrightnessPatch(50)); err != nil {
		t.Fatal(err)
	}
	close(bridge.lightGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := lightBrightness(t, hub, "light-1"); got != 50 {
		t.Errorf("spanning refresh regressed light-1 to %v, want 50", got)
	}
	if got := lightBrightness(t, hub, "light-2"); got != 50 {
		t.Errorf("spanning refresh regressed light-2 to %v, want 50", got)
	}
	if got := hub.StateOf(room).Brightness; got != 50 {
		t.Errorf("spanning refresh regressed room master to %v, want 50", got)
	}
}

// Regression: in colour (xy) mode the Bridge reports color_temperature
// with mirek null and mirek_valid false. Adopting that verbatim on a
// refresh made a temperature-capable light's temperature control
// disappear (the UI gates the slider on Mirek > 0). The last valid
// mirek must survive refreshes and events that report no valid mirek,
// while a new valid mirek still wins.
func TestRefreshPreservesLastValidMirekWhenBridgeReportsColourMode(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/room"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{
				"id":"room-1","type":"room","metadata":{"name":"Living Room"},
				"children":[{"rid":"light-1","rtype":"light"}],
				"services":[{"rid":"grp-1","rtype":"grouped_light"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{
				"id":"light-1","type":"light","metadata":{"name":"Ceiling"},
				"on":{"on":true},"dimming":{"brightness":80},
				"color_temperature":{"mirek":null,"mirek_valid":false,
					"mirek_schema":{"mirek_minimum":153,"mirek_maximum":500}},
				"color":{"xy":{"x":0.5,"y":0.4},"gamut_type":"C"}}]}`))
		case strings.HasSuffix(r.URL.Path, "/grouped_light"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[{
				"id":"grp-1","type":"grouped_light","on":{"on":true},
				"dimming":{"brightness":80},
				"color_temperature":{"mirek":null,"mirek_valid":false,
					"mirek_schema":{"mirek_minimum":153,"mirek_maximum":500}}}]}`))
		case strings.HasSuffix(r.URL.Path, "/device"):
			_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	hub := NewHub(hue.NewClient(strings.TrimPrefix(server.URL, "https://"), "k", hue.CertificateFingerprint(server.Certificate())), &store.Config{})

	schema := &hue.MirekSchema{MirekMinimum: 153, MirekMaximum: 500}
	hub.rooms = []hue.Room{{
		ID:       "room-1",
		Services: []hue.ResourceRef{{RID: "grp-1", RType: "grouped_light"}},
		Children: []hue.ResourceRef{{RID: "light-1", RType: "light"}},
	}}
	hub.lights = map[string]hue.Light{
		"light-1": {ID: "light-1", On: hue.OnOff{On: true}, Dimming: &hue.Dimming{Brightness: 80},
			ColorTemperature: &hue.ColorTemperature{Mirek: 370, MirekSchema: schema}},
	}
	hub.grouped = map[string]hue.GroupedLight{
		"grp-1": {ID: "grp-1", On: hue.OnOff{On: true}, Dimming: &hue.Dimming{Brightness: 80},
			ColorTemperature: &hue.ColorTemperature{Mirek: 370, MirekSchema: schema}},
	}
	hub.refreshed = true

	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	light, ok := hub.LightByID("light-1")
	if !ok || light.ColorTemperature == nil || light.ColorTemperature.Mirek != 370 {
		t.Fatalf("refresh with mirek null lost the last valid temp: %+v", light.ColorTemperature)
	}
	if light.ColorTemperature.MirekSchema == nil || light.ColorTemperature.MirekSchema.MirekMinimum != 153 {
		t.Errorf("preserved temp lost its schema: %+v", light.ColorTemperature)
	}
	if st := hub.StateOf(hub.Rooms()[0]); !st.HasTemp || st.Mirek != 370 {
		t.Errorf("room temp after refresh = %+v, want HasTemp with mirek 370", st)
	}

	// An event reporting mirek 0 / invalid must not erase it either.
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","color_temperature":{"mirek":0,"mirek_valid":false}}`),
	}})
	if light, _ = hub.LightByID("light-1"); light.ColorTemperature == nil || light.ColorTemperature.Mirek != 370 {
		t.Errorf("invalid-mirek event erased temp: %+v", light.ColorTemperature)
	}
	// mirek:0 (not null) so the merge actually zeroes the field and the
	// preservation path is what restores it; a JSON null would be a
	// no-op on merge and the assertion would pass without it.
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"grp-1","type":"grouped_light","color_temperature":{"mirek":0,"mirek_valid":false}}`),
	}})
	if grouped := hub.Snapshot().Grouped["grp-1"]; grouped.ColorTemperature == nil || grouped.ColorTemperature.Mirek != 370 {
		t.Errorf("invalid-mirek grouped event erased room temp: %+v", grouped.ColorTemperature)
	}

	// A genuinely new valid mirek wins over the preserved one.
	hub.ApplyEvent(hue.EventBatch{Type: "update", Data: []json.RawMessage{
		json.RawMessage(`{"id":"light-1","type":"light","color_temperature":{"mirek":300,"mirek_valid":true}}`),
	}})
	if light, _ = hub.LightByID("light-1"); light.ColorTemperature == nil || light.ColorTemperature.Mirek != 300 {
		t.Errorf("valid mirek event should win: %+v", light.ColorTemperature)
	}
}

func TestRunReturnsWhenCancelled(t *testing.T) {
	hub, _ := newTestHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		hub.Run(ctx)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Hub.Run did not return after cancellation")
	}
}
