package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	return NewHub(hue.NewClient(host, "k"), &store.Config{}), f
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
	l, ok := hub.LightByID("light-1")
	if !ok || l.Dimming == nil || l.Dimming.Brightness != 50 {
		t.Fatalf("light should mirror room brightness 50, got %+v", l.Dimming)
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
