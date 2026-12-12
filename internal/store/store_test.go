package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

func isolateConfigDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("APPDATA", root)
	// Resolve through platform rules: macOS uses
	// ~/Library/Application Support rather than XDG_CONFIG_HOME.
	dir, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestConfigRoundTripAndClone(t *testing.T) {
	isolateConfigDir(t)
	cfg := &Config{
		BridgeHost:       "bridge.local",
		BridgeID:         "bridge-1",
		CertFingerprint:  "abc123",
		DefaultRoomID:    "room-1",
		FavouriteRoomIDs: []string{"room-1"},
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.BridgeHost != cfg.BridgeHost || loaded.CertFingerprint != cfg.CertFingerprint || len(loaded.FavouriteRoomIDs) != 1 {
		t.Fatalf("unexpected config: %+v", loaded)
	}
	clone := loaded.Clone()
	clone.FavouriteRoomIDs[0] = "changed"
	if loaded.FavouriteRoomIDs[0] != "room-1" {
		t.Fatal("Clone shares the favourites backing array")
	}
}

func TestUpdateConfigSerializesWriters(t *testing.T) {
	isolateConfigDir(t)
	const writers = 40
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- UpdateConfig(func(cfg *Config) error {
				cfg.FavouriteRoomIDs = append(cfg.FavouriteRoomIDs, fmt.Sprintf("room-%d", i))
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.FavouriteRoomIDs) != writers {
		t.Fatalf("got %d favourites, want %d", len(cfg.FavouriteRoomIDs), writers)
	}
}

func TestSaveKeyHandlesNullFallbackFile(t *testing.T) {
	dir := isolateConfigDir(t)
	keyring.MockInitWithError(errors.New("no keychain"))
	t.Cleanup(keyring.MockInit)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey("bridge-1", "secret"); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKey("bridge-1")
	if err != nil || got != "secret" {
		t.Fatalf("LoadKey = %q, %v", got, err)
	}
}

func TestLoadKeyReportsAnUnavailableKeychain(t *testing.T) {
	isolateConfigDir(t)
	keyring.MockInitWithError(errors.New("keychain is locked"))
	t.Cleanup(keyring.MockInit)
	if _, err := LoadKey("bridge-1"); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable, got %v", err)
	}
}

func TestLoadKeyMissingKeyIsNotUnavailable(t *testing.T) {
	isolateConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if _, err := LoadKey("bridge-1"); err == nil || errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("expected a missing-key error, got %v", err)
	}
}

func TestDeleteKeySucceedsWhenKeychainUnavailable(t *testing.T) {
	isolateConfigDir(t)
	keyring.MockInitWithError(errors.New("no keychain"))
	t.Cleanup(keyring.MockInit)
	if err := SaveKey("bridge-1", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteKey("bridge-1"); err != nil {
		t.Fatalf("deleting a fallback-only key should succeed: %v", err)
	}
	if _, err := LoadKey("bridge-1"); err == nil {
		t.Fatal("key still exists after DeleteKey")
	}
}

func TestDeleteKeyStillClearsKeychainWhenFallbackIsMalformed(t *testing.T) {
	dir := isolateConfigDir(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if err := SaveKey("bridge-1", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := DeleteKey("bridge-1"); err == nil {
		t.Fatal("expected the malformed fallback file to be reported")
	}
	if _, err := keyring.Get(keyringService, "bridge-1"); err == nil {
		t.Fatal("keychain entry was not deleted despite the fallback error")
	}
}

func TestMalformedFallbackFileReturnsError(t *testing.T) {
	dir := isolateConfigDir(t)
	keyring.MockInitWithError(errors.New("no keychain"))
	t.Cleanup(keyring.MockInit)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey("bridge-1", "secret"); err == nil {
		t.Fatal("expected malformed credentials file to return an error")
	}
}
