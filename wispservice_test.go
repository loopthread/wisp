package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
	"wisp/internal/hue"
	"wisp/internal/store"
)

func isolateServiceConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
}

func TestGetStateUsesCachedBridgeIdentity(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	service := NewWispService()
	service.setHub(hub)
	service.setBridgeIdentity("bridge.local", "bridge-1")
	state := service.GetState()
	if !state.Paired || state.Bridge == nil || state.Bridge.Host != "bridge.local" || state.Bridge.BridgeID != "bridge-1" {
		t.Fatalf("unexpected bridge identity: %+v", state.Bridge)
	}
	if len(state.Rooms) != 1 || len(state.Lights) != 1 {
		t.Fatalf("unexpected state: %+v", state)
	}
}

func TestGetStateMarksFallbackDefaultRoom(t *testing.T) {
	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	hub.mu.Lock()
	hub.cfg.DefaultRoomID = "room-that-was-deleted"
	hub.mu.Unlock()

	service := NewWispService()
	service.setHub(hub)
	state := service.GetState()
	if len(state.Rooms) != 1 {
		t.Fatalf("unexpected rooms: %+v", state.Rooms)
	}
	if !state.Rooms[0].IsDefault {
		t.Fatal("the first room should be marked default when the saved room is gone")
	}
}

func TestGetStateReportsWaitingForKey(t *testing.T) {
	service := NewWispService()
	service.setBridgeIdentity("bridge.local", "bridge-1")
	service.setPendingBridgeError("waiting for the saved Bridge key")
	state := service.GetState()
	if !state.Paired || !state.WaitingForKey || state.Connected {
		t.Fatalf("unexpected pending state: %+v", state)
	}
	if state.Bridge == nil || state.Bridge.Host != "bridge.local" || state.Bridge.BridgeID != "bridge-1" {
		t.Fatalf("pending state lost the Bridge identity: %+v", state.Bridge)
	}
	if state.Error != "waiting for the saved Bridge key" {
		t.Fatalf("pending error = %q", state.Error)
	}

	hub, _ := newTestHub(t)
	if err := hub.Refresh(); err != nil {
		t.Fatal(err)
	}
	service.setHub(hub)
	state = service.GetState()
	if state.WaitingForKey || state.Error != "" {
		t.Fatalf("a live hub should clear the pending state: %+v", state)
	}
}

func TestBridgeTargetReportsUnavailableKey(t *testing.T) {
	isolateServiceConfig(t)
	if err := store.SaveConfig(&store.Config{
		BridgeHost:      "bridge.local",
		BridgeID:        "bridge-1",
		CertFingerprint: "pin",
	}); err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(errors.New("keychain is locked"))
	t.Cleanup(keyring.MockInit)

	host, bridgeID, key, fingerprint, configured, keyErr := bridgeTarget()
	if configured || keyErr == nil || !errors.Is(keyErr, store.ErrKeyUnavailable) {
		t.Fatalf("expected a pending keychain failure, got configured=%v err=%v", configured, keyErr)
	}
	if host != "bridge.local" || bridgeID != "bridge-1" || key != "" || fingerprint != "pin" {
		t.Fatalf("bridge identity was lost: %q %q %q %q", host, bridgeID, key, fingerprint)
	}
}

func TestPairStoresCertificatePinAndBootstraps(t *testing.T) {
	isolateServiceConfig(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`[{"success":{"username":"application-key"}}]`))
	}))
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "https://")

	service := NewWispService()
	var gotHost, gotID, gotFingerprint string
	service.OnPaired = func(host, bridgeID, fingerprint string) error {
		gotHost, gotID, gotFingerprint = host, bridgeID, fingerprint
		return nil
	}
	result := service.Pair(host, "bridge-1")
	if !result.Success {
		t.Fatalf("Pair failed: %s", result.Error)
	}
	if gotHost != host || gotID != "bridge-1" || gotFingerprint != hue.CertificateFingerprint(server.Certificate()) {
		t.Fatalf("unexpected bootstrap arguments: %q %q %q", gotHost, gotID, gotFingerprint)
	}
	cfg, err := store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BridgeHost != host || cfg.BridgeID != "bridge-1" || cfg.CertFingerprint != gotFingerprint {
		t.Fatalf("unexpected saved config: %+v", cfg)
	}
	if key, err := store.LoadKey("bridge-1"); err != nil || key != "application-key" {
		t.Fatalf("LoadKey = %q, %v", key, err)
	}
}

func TestForgetClearsBridgeAndInvokesTeardown(t *testing.T) {
	isolateServiceConfig(t)
	cfg := &store.Config{
		BridgeHost:       "bridge.local",
		BridgeID:         "bridge-1",
		CertFingerprint:  "pin",
		DefaultRoomID:    "room-1",
		FavouriteRoomIDs: []string{"room-1"},
	}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKey("bridge-1", "application-key"); err != nil {
		t.Fatal(err)
	}
	service := NewWispService()
	service.setHub(NewHub(nil, cfg))
	tornDown := false
	service.OnForgotten = func() { tornDown = true }
	result := service.Forget()
	if !result.Success {
		t.Fatalf("Forget failed: %s", result.Error)
	}
	if !tornDown || service.hub() != nil {
		t.Fatal("Forget did not tear down live control")
	}
	saved, err := store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved.BridgeHost != "" || saved.BridgeID != "" || saved.CertFingerprint != "" || saved.DefaultRoomID != "" || len(saved.FavouriteRoomIDs) != 0 {
		t.Fatalf("config was not cleared: %+v", saved)
	}
	if _, err := store.LoadKey("bridge-1"); err == nil {
		t.Fatal("application key still exists after Forget")
	}
}

func TestForgetRemovesLegacyHostKey(t *testing.T) {
	isolateServiceConfig(t)
	cfg := &store.Config{BridgeHost: "bridge.local", CertFingerprint: "pin"}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKey("bridge.local", "application-key"); err != nil {
		t.Fatal(err)
	}
	service := NewWispService()
	result := service.Forget()
	if !result.Success {
		t.Fatalf("Forget failed: %s", result.Error)
	}
	if _, err := store.LoadKey("bridge.local"); err == nil {
		t.Fatal("legacy host key still exists after Forget")
	}
}

func TestSetDefaultRoomPropagatesPersistenceFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocker)
	t.Setenv("HOME", blocker)
	t.Setenv("APPDATA", blocker)
	hub := NewHub(nil, &store.Config{})
	hub.rooms = []hue.Room{{ID: "room-1"}}
	if err := hub.SetDefaultRoom("room-1"); err == nil {
		t.Fatal("expected config persistence error")
	}
}

func TestPairReportsBootstrapFailure(t *testing.T) {
	isolateServiceConfig(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"success":{"username":"application-key"}}]`))
	}))
	t.Cleanup(server.Close)
	service := NewWispService()
	service.OnPaired = func(string, string, string) error { return errors.New("boom") }
	result := service.Pair(strings.TrimPrefix(server.URL, "https://"), "bridge-1")
	if result.Success || !strings.Contains(result.Error, "boom") {
		t.Fatalf("expected bootstrap failure, got %+v", result)
	}
}

func TestInstallerArtifact(t *testing.T) {
	cases := map[string]bool{
		"wisp-0.2.0-windows-amd64.exe":        true,
		"wisp-0.2.0-macos-arm64.dmg":          true,
		"wisp-0.2.0-windows-amd64.EXE":        true,
		"wisp-0.2.0-linux-x86_64.tar.gz":      false,
		"wisp-0.2.0-linux-x86_64.AppImage":    false,
		"wisp-0.2.0-unstable.20261209.tar.gz": false,
	}
	for name, want := range cases {
		if got := installerArtifact(name); got != want {
			t.Errorf("installerArtifact(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestBuildUpdateStatusPrefersLiveState(t *testing.T) {
	last := &UpdateStatusDTO{
		State:     "available",
		Available: true,
		Version:   "0.2.0",
		Notes:     "notes",
	}
	available := buildUpdateStatus("0.1.0", "stable", "available", last)
	if !available.Available || available.Version != "0.2.0" {
		t.Fatalf("available status: %+v", available)
	}

	ready := buildUpdateStatus("0.1.0", "stable", "ready", last)
	if ready.Available {
		t.Fatalf("staged update must not be offered again: %+v", ready)
	}
	if ready.State != "ready" || ready.Version != "0.2.0" {
		t.Fatalf("ready status lost staged version: %+v", ready)
	}

	failed := buildUpdateStatus("0.1.0", "stable", "error", &UpdateStatusDTO{
		Available: true,
		Error:     "boom",
	})
	if failed.Available || failed.Error != "boom" {
		t.Fatalf("error status: %+v", failed)
	}
}

func TestSetUpdateChannelForcesOneCheck(t *testing.T) {
	isolateServiceConfig(t)
	service := NewWispService()

	if result := service.SetUpdateChannel("stable"); !result.Success {
		t.Fatalf("set channel: %+v", result)
	}
	if service.forceNextUpdateCheck() {
		t.Fatal("selecting the current channel must not force a downgrade check")
	}
	if result := service.SetUpdateChannel("unstable"); !result.Success {
		t.Fatalf("set channel: %+v", result)
	}
	if !service.forceNextUpdateCheck() {
		t.Fatal("changing channels should force the next check")
	}
	service.consumeUpdateForce()
	service.lastUpdate = &UpdateStatusDTO{State: "available", Available: true}
	if result := service.SetUpdateChannel("unstable"); !result.Success {
		t.Fatalf("set channel: %+v", result)
	}
	if service.forceNextUpdateCheck() {
		t.Fatal("reselecting the same channel must not force another check")
	}
	if service.lastUpdate == nil {
		t.Fatal("reselecting the same channel must not discard the last check result")
	}
}

func TestUpdateChannelPersists(t *testing.T) {
	isolateServiceConfig(t)
	service := NewWispService()
	if got := service.updateChannel(); got != "stable" {
		t.Fatalf("default channel = %q, want stable", got)
	}
	if result := service.SetUpdateChannel("unstable"); !result.Success {
		t.Fatalf("set channel: %+v", result)
	}
	if got := service.updateChannel(); got != "unstable" {
		t.Fatalf("channel = %q, want unstable", got)
	}
	if result := service.SetUpdateChannel("beta"); result.Success {
		t.Fatal("invalid channel should be rejected")
	}

	status := service.UpdateStatus()
	if status.Channel != "unstable" || status.CurrentVersion != appVersion || status.State != "unconfigured" {
		t.Fatalf("status: %+v", status)
	}
	if check := service.CheckForUpdate(); check.Error == "" {
		t.Fatal("check without an updater should report an error")
	}
}
