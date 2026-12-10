// Package store persists Wisp's non-secret configuration (JSON in the
// user config dir) and the Hue application key (OS keychain, with a
// 0600-file fallback when no keychain is available).
package store

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "wisp"
	appDirName     = "wisp"
)

// Config holds non-secret preferences. The application key is never
// stored here (see SaveKey/LoadKey).
type Config struct {
	BridgeHost       string   `json:"bridge_host"`
	BridgeID         string   `json:"bridge_id,omitempty"`
	CertFingerprint  string   `json:"cert_fingerprint,omitempty"`
	DefaultRoomID    string   `json:"default_room_id,omitempty"`
	FavouriteRoomIDs []string `json:"favourite_room_ids,omitempty"`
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

// LoadConfig returns the saved config, or an empty Config if none exists yet.
func LoadConfig() (*Config, error) {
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

// SaveConfig writes the config file (0600).
func SaveConfig(c *Config) error {
	p, err := configPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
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
	if err != nil {
		return credentialFile{}, p, err
	}
	var m credentialFile
	return m, p, json.Unmarshal(data, &m)
}

// SaveKey stores the application key in the OS keychain. If no keychain
// is available (e.g. headless Linux without a Secret Service), it falls
// back to a 0600 JSON file and logs a warning.
func SaveKey(bridgeID, key string) error {
	if err := keyring.Set(keyringService, bridgeID, key); err == nil {
		return nil
	} else {
		log.Printf("store: OS keychain unavailable (%v); falling back to 0600 credentials file", err)
	}
	m, p, _ := loadCredentialFile()
	m[bridgeID] = key
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

// LoadKey retrieves the application key, trying the OS keychain first,
// then the fallback file.
func LoadKey(bridgeID string) (string, error) {
	if key, err := keyring.Get(keyringService, bridgeID); err == nil {
		return key, nil
	}
	m, _, err := loadCredentialFile()
	if err != nil {
		return "", fmt.Errorf("no stored application key for bridge %s", bridgeID)
	}
	key, ok := m[bridgeID]
	if !ok || key == "" {
		return "", fmt.Errorf("no stored application key for bridge %s", bridgeID)
	}
	return key, nil
}

// DeleteKey removes the application key from both stores (best effort).
func DeleteKey(bridgeID string) {
	_ = keyring.Delete(keyringService, bridgeID)
	if m, p, err := loadCredentialFile(); err == nil {
		delete(m, bridgeID)
		if data, err := json.Marshal(m); err == nil {
			_ = os.WriteFile(p, data, 0o600)
		}
	}
}
