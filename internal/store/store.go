// Package store persists Wisp's non-secret configuration (JSON in the
// user config dir) and the Hue application key (OS keychain, with a
// 0600-file fallback when no keychain is available).
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "wisp"
	appDirName     = "wisp"
)

var (
	configMu       sync.Mutex
	credentialMu   sync.Mutex
	errNilConfig   = errors.New("config must not be nil")
	errEmptyBridge = errors.New("bridge ID must not be empty")
	errEmptyKey    = errors.New("application key must not be empty")

	// ErrKeyUnavailable means the key may exist but the OS keychain cannot
	// be read right now, for example while it is still starting at login.
	// Callers can retry instead of treating the Bridge as unpaired.
	ErrKeyUnavailable = errors.New("application key is temporarily unavailable")
)

// Config holds non-secret preferences. The application key is never
// stored here (see SaveKey/LoadKey).
type Config struct {
	BridgeHost       string   `json:"bridge_host"`
	BridgeID         string   `json:"bridge_id,omitempty"`
	CertFingerprint  string   `json:"cert_fingerprint,omitempty"`
	DefaultRoomID    string   `json:"default_room_id,omitempty"`
	FavouriteRoomIDs []string `json:"favourite_room_ids,omitempty"`
	UpdateChannel    string   `json:"update_channel,omitempty"`
}

// Clone returns a deep copy safe to publish or mutate independently.
func (c *Config) Clone() *Config {
	if c == nil {
		return &Config{}
	}
	out := *c
	out.FavouriteRoomIDs = append([]string(nil), c.FavouriteRoomIDs...)
	return &out
}

func dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(base, appDirName)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

// ConfigDir returns (creating if needed) the Wisp config directory.
func ConfigDir() (string, error) { return dir() }

func configPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

func loadConfigUnlocked() (*Config, error) {
	p, err := configPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// LoadConfig returns the saved config, or an empty Config if none exists yet.
func LoadConfig() (*Config, error) {
	configMu.Lock()
	defer configMu.Unlock()
	return loadConfigUnlocked()
}

func saveConfigUnlocked(c *Config) error {
	if c == nil {
		return errNilConfig
	}
	p, err := configPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c.Clone(), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(p, data, 0o600)
}

// SaveConfig writes the config file atomically (0600).
func SaveConfig(c *Config) error {
	configMu.Lock()
	defer configMu.Unlock()
	return saveConfigUnlocked(c)
}

// UpdateConfig applies fn to the current config and persists it atomically.
// The callback runs while the store lock is held and must not call back into
// LoadConfig, SaveConfig, or UpdateConfig.
func UpdateConfig(fn func(*Config) error) error {
	configMu.Lock()
	defer configMu.Unlock()
	cfg, err := loadConfigUnlocked()
	if err != nil {
		return err
	}
	if err := fn(cfg); err != nil {
		return err
	}
	return saveConfigUnlocked(cfg)
}

func credentialsPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "credentials.json"), nil
}

type credentialFile map[string]string // bridgeID -> application key

func loadCredentialFile() (credentialFile, string, error) {
	p, err := credentialsPath()
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return credentialFile{}, p, nil
	}
	if err != nil {
		return nil, p, err
	}
	var m credentialFile
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, p, err
	}
	if m == nil {
		m = credentialFile{}
	}
	return m, p, nil
}

// SaveKey stores the application key in the OS keychain. If no keychain
// is available (e.g. headless Linux without a Secret Service), it falls
// back to a 0600 JSON file and logs a warning.
func SaveKey(bridgeID, key string) error {
	if bridgeID == "" {
		return errEmptyBridge
	}
	if key == "" {
		return errEmptyKey
	}
	if err := keyring.Set(keyringService, bridgeID, key); err == nil {
		return nil
	} else {
		log.Printf("store: OS keychain unavailable (%v); falling back to 0600 credentials file", err)
	}

	credentialMu.Lock()
	defer credentialMu.Unlock()
	m, p, err := loadCredentialFile()
	if err != nil {
		return fmt.Errorf("load credentials fallback: %w", err)
	}
	m[bridgeID] = key
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(p, data, 0o600)
}

// LoadKey retrieves the application key, trying the OS keychain first,
// then the fallback file. An unavailable keychain is reported as
// ErrKeyUnavailable so startup can wait for the desktop session to finish
// bringing the keychain up; a genuinely missing key is a plain error.
func LoadKey(bridgeID string) (string, error) {
	if bridgeID == "" {
		return "", errEmptyBridge
	}
	key, keyErr := keyring.Get(keyringService, bridgeID)
	if keyErr == nil {
		return key, nil
	}
	credentialMu.Lock()
	m, _, fallbackErr := loadCredentialFile()
	credentialMu.Unlock()
	if fallbackErr != nil {
		if keyErr != nil && !errors.Is(keyErr, keyring.ErrNotFound) {
			return "", fmt.Errorf("%w for bridge %s: %v", ErrKeyUnavailable, bridgeID, errors.Join(keyErr, fallbackErr))
		}
		return "", fmt.Errorf("load credentials fallback for bridge %s: %w", bridgeID, fallbackErr)
	}
	if key, ok := m[bridgeID]; ok && key != "" {
		return key, nil
	}
	if keyErr != nil && !errors.Is(keyErr, keyring.ErrNotFound) {
		return "", fmt.Errorf("%w for bridge %s: %v", ErrKeyUnavailable, bridgeID, keyErr)
	}
	return "", fmt.Errorf("no stored application key for bridge %s", bridgeID)
}

// DeleteKey removes the application key from both stores.
func DeleteKey(bridgeID string) error {
	if bridgeID == "" {
		return errEmptyBridge
	}

	// Remove the fallback entry first. If the key was stored there, the
	// keychain was unavailable when it was saved; a failing keychain delete
	// then only means there is no keychain to clean up, not that the key
	// survived in the usable store.
	credentialMu.Lock()
	m, p, fallbackErr := loadCredentialFile()
	hadFallback := false
	if fallbackErr == nil {
		_, hadFallback = m[bridgeID]
	}
	if hadFallback {
		delete(m, bridgeID)
		data, err := json.Marshal(m)
		if err == nil {
			err = writeFileAtomic(p, data, 0o600)
		}
		if err != nil {
			credentialMu.Unlock()
			return errors.Join(err, deleteKeychainKey(bridgeID, false))
		}
	}
	credentialMu.Unlock()

	keychainErr := deleteKeychainKey(bridgeID, hadFallback)
	if fallbackErr != nil {
		return errors.Join(fmt.Errorf("load credentials fallback: %w", fallbackErr), keychainErr)
	}
	return keychainErr
}

// deleteKeychainKey removes one keychain entry. hadFallback means the key was
// also removed from the 0600 fallback file, so a keychain that is unavailable
// (or otherwise refuses the delete) has nothing left to expose to Wisp.
func deleteKeychainKey(bridgeID string, hadFallback bool) error {
	if err := keyring.Delete(keyringService, bridgeID); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		if hadFallback {
			log.Printf("store: removed fallback key for %s; OS keychain delete failed: %v", bridgeID, err)
			return nil
		}
		return fmt.Errorf("delete keychain entry: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) (result error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".wisp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
