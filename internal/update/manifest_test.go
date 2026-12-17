package update

import "testing"

func TestParseManifest(t *testing.T) {
	data := []byte(`{
		"schemaVersion": 1,
		"app": "wisp",
		"version": "0.2.0",
		"channel": "stable",
		"tag": "v0.2.0",
		"commit": "abc123",
		"publishedAt": "2026-01-02T03:04:05Z",
		"assets": [{"name": "wisp-0.2.0-linux-x86_64.tar.gz", "sha256": "aa", "size": 42}]
	}`)
	m, err := ParseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "0.2.0" || m.Channel != "stable" {
		t.Fatalf("manifest: %+v", m)
	}
	asset, ok := m.AssetByName("wisp-0.2.0-linux-x86_64.tar.gz")
	if !ok || asset.Size != 42 || asset.SHA256 != "aa" {
		t.Fatalf("asset: %+v ok=%v", asset, ok)
	}
	if _, ok := m.AssetByName("wisp-0.2.0-macos-arm64.tar.gz"); ok {
		t.Error("unexpected asset match")
	}
}

func TestParseManifestRejectsBadDocuments(t *testing.T) {
	cases := map[string]string{
		"bad schema": `{"schemaVersion": 2, "app": "wisp", "version": "0.2.0"}`,
		"other app":  `{"schemaVersion": 1, "app": "ferocast", "version": "0.2.0"}`,
		"no version": `{"schemaVersion": 1, "app": "wisp"}`,
		"bad json":   `{`,
	}
	for name, data := range cases {
		if _, err := ParseManifest([]byte(data)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestTargetAndAssetName(t *testing.T) {
	cases := []struct {
		platform, arch, target string
		ok                     bool
	}{
		{"linux", "amd64", "linux-x86_64", true},
		{"linux", "arm64", "linux-arm64", true},
		{"windows", "amd64", "windows-amd64", true},
		{"darwin", "arm64", "macos-arm64", true},
		{"darwin", "amd64", "", false},
	}
	for _, c := range cases {
		target, ok := Target(c.platform, c.arch)
		if target != c.target || ok != c.ok {
			t.Errorf("Target(%s, %s) = %q, %v; want %q, %v", c.platform, c.arch, target, ok, c.target, c.ok)
		}
	}

	stable := []struct {
		platform, arch, target string
		appImage               bool
		want                   string
	}{
		{"linux", "amd64", "linux-x86_64", false, "wisp-0.2.0-linux-x86_64.tar.gz"},
		{"linux", "amd64", "linux-x86_64", true, "wisp-0.2.0-linux-x86_64.AppImage"},
		{"linux", "arm64", "linux-arm64", false, "wisp-0.2.0-linux-arm64.tar.gz"},
		{"linux", "arm64", "linux-arm64", true, "wisp-0.2.0-linux-arm64.AppImage"},
		{"windows", "amd64", "windows-amd64", false, "wisp-0.2.0-windows-amd64.exe"},
		{"darwin", "arm64", "macos-arm64", false, "wisp-0.2.0-macos-arm64.dmg"},
	}
	for _, c := range stable {
		got, ok := AssetNameFor("v0.2.0", "stable", c.platform, c.arch, c.appImage)
		if !ok || got != c.want {
			t.Errorf("AssetNameFor(stable, %s/%s, appImage=%v) = %q, %v; want %q, true", c.platform, c.arch, c.appImage, got, ok, c.want)
		}
	}

	unstable := []struct {
		platform, arch, want string
		ok                   bool
	}{
		{"linux", "amd64", "wisp-0.2.0-linux-x86_64.tar.gz", true},
		{"windows", "amd64", "wisp-0.2.0-windows-amd64.tar.gz", true},
		{"darwin", "arm64", "wisp-0.2.0-macos-arm64.tar.gz", true},
		{"linux", "arm64", "", false},
		{"darwin", "amd64", "", false},
	}
	for _, c := range unstable {
		got, ok := AssetNameFor("v0.2.0", "unstable", c.platform, c.arch, true)
		if got != c.want || ok != c.ok {
			t.Errorf("AssetNameFor(unstable, %s/%s) = %q, %v; want %q, %v", c.platform, c.arch, got, ok, c.want, c.ok)
		}
	}
}
