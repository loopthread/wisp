package hue

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const fakeRooms = `{"errors":[],"data":[{
  "id":"room-1","type":"room",
  "metadata":{"name":"Living Room","archetype":"living_room"},
  "children":[{"rid":"light-1","rtype":"light"},{"rid":"light-2","rtype":"light"}],
  "services":[{"rid":"grouped-1","rtype":"grouped_light"}]
}]}`

const fakeLights = `{"errors":[],"data":[{
  "id":"light-1","type":"light",
  "metadata":{"name":"Ceiling","archetype":"bulb"},
  "on":{"on":true},
  "dimming":{"brightness":80.0},
  "color_temperature":{"mirek":370,"mirek_schema":{"mirek_minimum":153,"mirek_maximum":500}},
  "color":{"xy":{"x":0.5,"y":0.4},"gamut_type":"C"}
},{
  "id":"light-2","type":"light",
  "metadata":{"name":"Lamp"},
  "on":{"on":false}
}]}`

func fakeBridge(t *testing.T, handler http.HandlerFunc) (*Client, string) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "https://")
	return NewClient(host, "test-key", CertificateFingerprint(srv.Certificate())), host
}

func TestListRoomsParsesGroupedLight(t *testing.T) {
	client, _ := fakeBridge(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("hue-application-key"); got != "test-key" {
			t.Errorf("missing/wrong hue-application-key header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fakeRooms))
	})
	rooms, err := client.ListRooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rooms) != 1 || rooms[0].Metadata.Name != "Living Room" {
		t.Fatalf("unexpected rooms: %+v", rooms)
	}
	if got := rooms[0].GroupedLightID(); got != "grouped-1" {
		t.Errorf("GroupedLightID = %q, want grouped-1", got)
	}
}

func TestListLightsParsesCapabilities(t *testing.T) {
	client, _ := fakeBridge(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(fakeLights))
	})
	lights, err := client.ListLights(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(lights) != 2 {
		t.Fatalf("got %d lights, want 2", len(lights))
	}
	ceil := lights[0]
	if !ceil.On.On || !ceil.SupportsDimming() || !ceil.SupportsTemp() || !ceil.SupportsColor() {
		t.Errorf("ceiling light capabilities wrong: %+v", ceil)
	}
	if ceil.Dimming.Brightness != 80 || ceil.ColorTemperature.Mirek != 370 {
		t.Errorf("unexpected dimming/temp: %+v %+v", ceil.Dimming, ceil.ColorTemperature)
	}
	lamp := lights[1]
	if lamp.On.On || lamp.SupportsDimming() || lamp.SupportsColor() {
		t.Errorf("lamp should be a plain on/off light: %+v", lamp)
	}
}

func TestClientSurfacesAPIErrors(t *testing.T) {
	client, _ := fakeBridge(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"description":"unauthorized user"}],"data":[]}`))
	})
	if _, err := client.ListRooms(context.Background()); err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("expected unauthorized error, got %v", err)
	}
}

func TestClientRejectsChangedCertificatePin(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	}))
	t.Cleanup(server.Close)
	client := NewClient(strings.TrimPrefix(server.URL, "https://"), "test-key", strings.Repeat("0", 64))
	if _, err := client.ListRooms(context.Background()); err == nil || !strings.Contains(err.Error(), "certificate changed") {
		t.Fatalf("expected certificate pin mismatch, got %v", err)
	}
}

func TestClientRequiresCertificatePin(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[],"data":[]}`))
	}))
	t.Cleanup(server.Close)
	client := NewClient(strings.TrimPrefix(server.URL, "https://"), "test-key", "")
	if _, err := client.ListRooms(context.Background()); err == nil || !strings.Contains(err.Error(), "pin is missing") {
		t.Fatalf("expected missing pin error, got %v", err)
	}
}

func TestPairCapturesCertificateFingerprint(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`[{"success":{"username":"application-key"}}]`))
	}))
	t.Cleanup(server.Close)
	key, fingerprint, err := Pair(context.Background(), strings.TrimPrefix(server.URL, "https://"), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if key != "application-key" {
		t.Fatalf("key = %q", key)
	}
	if fingerprint != CertificateFingerprint(server.Certificate()) {
		t.Fatalf("fingerprint = %q", fingerprint)
	}
}
