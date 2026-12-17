// Package update adapts Wisp's release manifest (manifest.json) to the
// Wails updater. The manifest is the only source of versions, asset names
// and checksums; GitHub releases are only used to locate the files.
package update

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// App is the manifest app name Wisp publishes.
const App = "wisp"

// ManifestAsset is the name of the manifest attached to every release.
const ManifestAsset = "manifest.json"

// Manifest is the schemaVersion 1 document published with every release
// by the shared Loopthread publish workflow.
type Manifest struct {
	SchemaVersion int       `json:"schemaVersion"`
	App           string    `json:"app"`
	Version       string    `json:"version"`
	Channel       string    `json:"channel"`
	Tag           string    `json:"tag"`
	Commit        string    `json:"commit"`
	PublishedAt   time.Time `json:"publishedAt"`
	Assets        []Asset   `json:"assets"`
}

// Asset is one downloadable file with its checksum and size.
type Asset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ParseManifest decodes and validates a release manifest.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported manifest schema %d", m.SchemaVersion)
	}
	if m.App != App {
		return nil, fmt.Errorf("manifest is for app %q, want %q", m.App, App)
	}
	if strings.TrimSpace(m.Version) == "" {
		return nil, fmt.Errorf("manifest has no version")
	}
	return &m, nil
}

// AssetByName returns the asset with the exact contract name.
func (m *Manifest) AssetByName(name string) (Asset, bool) {
	for _, a := range m.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// Target maps a platform/arch pair to the release target suffix used in
// asset names.
func Target(platform, arch string) (string, bool) {
	switch platform + "/" + arch {
	case "linux/amd64":
		return "linux-x86_64", true
	case "linux/arm64":
		return "linux-arm64", true
	case "windows/amd64":
		return "windows-amd64", true
	case "darwin/arm64":
		return "macos-arm64", true
	}
	return "", false
}

// AssetName is the exact release-contract filename for a channel and target.
// Stable desktop targets use the contract §8 names; the unstable channel
// keeps publishing raw .tar.gz archives.
func AssetName(version, channel, target string) string {
	v := strings.TrimPrefix(version, "v")
	if channel == "unstable" {
		return fmt.Sprintf("wisp-%s-%s.tar.gz", v, target)
	}
	switch target {
	case "windows-amd64":
		return fmt.Sprintf("wisp-%s-%s.exe", v, target)
	case "macos-arm64":
		return fmt.Sprintf("wisp-%s-%s.dmg", v, target)
	default:
		return fmt.Sprintf("wisp-%s-%s.tar.gz", v, target)
	}
}

// LinuxAppImageName is the stable Linux AppImage filename for a version and
// target.
func LinuxAppImageName(version, target string) string {
	return fmt.Sprintf("wisp-%s-%s.AppImage", strings.TrimPrefix(version, "v"), target)
}

// AssetNameFor returns the exact release-contract filename for a version,
// channel and platform/arch. On stable Linux, appImage selects the AppImage
// instead of the binary archive. It reports false for combinations the
// channel does not publish (such as Linux arm64 on unstable).
func AssetNameFor(version, channel, platform, arch string, appImage bool) (string, bool) {
	target, ok := Target(platform, arch)
	if !ok {
		return "", false
	}
	if channel == "unstable" {
		switch target {
		case "linux-x86_64", "windows-amd64", "macos-arm64":
			return AssetName(version, channel, target), true
		default:
			return "", false
		}
	}
	if platform == "linux" && appImage {
		return LinuxAppImageName(version, target), true
	}
	return AssetName(version, channel, target), true
}
