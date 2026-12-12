package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

const testPayload = "payload"

type testRelease struct {
	mu       sync.Mutex
	paths    []string
	manifest string
}

func (r *testRelease) hits(path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.paths {
		if p == path {
			n++
		}
	}
	return n
}

func newTestProvider(t *testing.T, channel, currentManifestVersion string) (*ManifestProvider, *testRelease) {
	t.Helper()
	assetName := fmt.Sprintf("wisp-%s-linux-x86_64.tar.gz", currentManifestVersion)
	state := &testRelease{manifest: fmt.Sprintf(`{
		"schemaVersion": 1,
		"app": "wisp",
		"version": %q,
		"channel": "stable",
		"tag": "v%s",
		"publishedAt": "2026-01-02T03:04:05Z",
		"assets": [{
			"name": %q,
			"sha256": "%x",
			"size": %d
		}]
	}`, currentManifestVersion, currentManifestVersion, assetName, sha256.Sum256([]byte(testPayload)), len(testPayload))}

	mux := http.NewServeMux()
	release := func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		state.paths = append(state.paths, r.URL.Path)
		state.mu.Unlock()
		fmt.Fprintf(w, `{"tag_name":"v%s","body":"Release notes","assets":[
			{"name":"manifest.json","size":100,"browser_download_url":"http://%s/download/manifest.json"},
			{"name":%q,"size":%d,"browser_download_url":"http://%s/download/%s"}
		]}`, currentManifestVersion, r.Host, assetName, len(testPayload), r.Host, assetName)
	}
	mux.HandleFunc("/repos/loopthread/wisp/releases/latest", release)
	mux.HandleFunc("/repos/loopthread/wisp/releases/tags/unstable", release)
	mux.HandleFunc("/download/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		_, _ = w.Write([]byte(state.manifest))
	})
	mux.HandleFunc("/download/wisp-0.2.0-linux-x86_64.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(testPayload))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p := NewManifestProvider("loopthread/wisp", func() string { return channel })
	p.BaseURL = srv.URL
	return p, state
}

func TestManifestProviderCheckAndDownload(t *testing.T) {
	p, _ := newTestProvider(t, "stable", "0.2.0")
	ctx := context.Background()
	rel, err := p.Check(ctx, updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if rel == nil {
		t.Fatal("expected an update")
	}
	if rel.Version != "0.2.0" || rel.Channel != "stable" {
		t.Fatalf("release: %+v", rel)
	}
	if rel.Artifact.Filename != "wisp-0.2.0-linux-x86_64.tar.gz" || rel.Artifact.Size != int64(len(testPayload)) {
		t.Fatalf("artifact: %+v", rel.Artifact)
	}
	if rel.Notes != "Release notes" {
		t.Errorf("notes = %q", rel.Notes)
	}
	wantDigest := sha256.Sum256([]byte(testPayload))
	if rel.Verification == nil || rel.Verification.DigestAlgo != "sha256" || !bytes.Equal(rel.Verification.Digest, wantDigest[:]) {
		t.Fatalf("verification: %+v", rel.Verification)
	}

	var buf bytes.Buffer
	var progress int64
	if err := p.Download(ctx, rel, &buf, func(written, _ int64) { progress = written }); err != nil {
		t.Fatal(err)
	}
	if buf.String() != testPayload {
		t.Errorf("downloaded %q", buf.String())
	}
	if progress != int64(len(testPayload)) {
		t.Errorf("progress = %d", progress)
	}
}

func TestManifestProviderEmptyCurrentVersionOffersRelease(t *testing.T) {
	p, _ := newTestProvider(t, "stable", "0.2.0")
	rel, err := p.Check(context.Background(), updater.CheckRequest{Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if rel == nil || rel.Version != "0.2.0" {
		t.Fatalf("an unknown current version should accept the release, got %+v", rel)
	}
}

func TestManifestProviderUpToDate(t *testing.T) {
	p, _ := newTestProvider(t, "stable", "0.2.0")
	rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.2.0", Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if rel != nil {
		t.Fatalf("expected no update, got %+v", rel)
	}
}

func TestManifestProviderUnstableUsesMovingTag(t *testing.T) {
	p, state := newTestProvider(t, "unstable", "0.2.0")
	_, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if state.hits("/repos/loopthread/wisp/releases/tags/unstable") != 1 {
		t.Errorf("unstable channel should read the moving tag, paths: %v", state.paths)
	}
	if state.hits("/repos/loopthread/wisp/releases/latest") != 0 {
		t.Errorf("unstable channel must not read latest, paths: %v", state.paths)
	}
}

func TestManifestProviderUnsupportedPlatform(t *testing.T) {
	p, _ := newTestProvider(t, "stable", "0.2.0")
	if _, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "darwin", Arch: "amd64"}); err == nil {
		t.Fatal("expected an error for an unsupported platform")
	}
}

func TestManifestProviderMissingAsset(t *testing.T) {
	p, state := newTestProvider(t, "stable", "0.2.0")
	state.manifest = `{"schemaVersion":1,"app":"wisp","version":"0.2.0","channel":"stable","assets":[]}`
	if _, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "linux", Arch: "amd64"}); err == nil {
		t.Fatal("expected an error for a missing asset")
	}
}

func TestManifestProviderRejectsInvalidAssetMetadata(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(testPayload)))
	cases := map[string]string{
		"short digest": fmt.Sprintf(`{"schemaVersion":1,"app":"wisp","version":"0.2.0","channel":"stable","assets":[{"name":"wisp-0.2.0-linux-x86_64.tar.gz","sha256":"aa","size":%d}]}`, len(testPayload)),
		"zero size":    fmt.Sprintf(`{"schemaVersion":1,"app":"wisp","version":"0.2.0","channel":"stable","assets":[{"name":"wisp-0.2.0-linux-x86_64.tar.gz","sha256":%q,"size":0}]}`, digest),
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			p, state := newTestProvider(t, "stable", "0.2.0")
			state.manifest = manifest
			if _, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "linux", Arch: "amd64"}); err == nil {
				t.Fatal("expected invalid asset metadata to be rejected")
			}
		})
	}
}

func TestManifestProviderDownloadRejectsWrongSize(t *testing.T) {
	p, state := newTestProvider(t, "stable", "0.2.0")
	state.manifest = strings.Replace(state.manifest, fmt.Sprintf(`"size": %d`, len(testPayload)), fmt.Sprintf(`"size": %d`, len(testPayload)+1), 1)
	rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.1.0", Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err = p.Download(context.Background(), rel, &buf, nil)
	if err == nil || !strings.Contains(err.Error(), "want") {
		t.Fatalf("expected a size mismatch error, got %v", err)
	}
}

func TestManifestProviderForceAllowsChannelSwitchDowngrade(t *testing.T) {
	p, _ := newTestProvider(t, "unstable", "0.1.0")
	forced := true
	consumed := 0
	p.ForceCheck = func() bool { return forced }
	p.ConsumeForce = func() { forced = false; consumed++ }

	req := updater.CheckRequest{CurrentVersion: "0.2.0", Platform: "linux", Arch: "amd64"}
	rel, err := p.Check(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if rel == nil || rel.Version != "0.1.0" {
		t.Fatalf("explicit switch should offer 0.1.0 despite 0.2.0 being current, got %+v", rel)
	}
	if forced || consumed != 1 {
		t.Fatalf("force flag not consumed: forced=%v consumed=%d", forced, consumed)
	}

	// A later check on the same channel is a normal SemVer comparison again.
	rel, err = p.Check(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if rel != nil {
		t.Fatalf("downgrade should not be offered twice, got %+v", rel)
	}
}

func TestManifestProviderForceSkipsSameVersion(t *testing.T) {
	p, _ := newTestProvider(t, "stable", "0.2.0")
	forced := true
	consumed := 0
	p.ForceCheck = func() bool { return forced }
	p.ConsumeForce = func() { forced = false; consumed++ }

	rel, err := p.Check(context.Background(), updater.CheckRequest{CurrentVersion: "0.2.0", Platform: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if rel != nil {
		t.Fatalf("same version must not be offered as an update, got %+v", rel)
	}
	if forced || consumed != 1 {
		t.Fatalf("force flag not consumed: forced=%v consumed=%d", forced, consumed)
	}
}

func TestManifestProviderDownloadIgnoresClientTimeout(t *testing.T) {
	const payload = "slow payload"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload[:4]))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(payload[4:]))
	}))
	t.Cleanup(srv.Close)

	// The API client has a short overall timeout; the download must not
	// inherit it, because http.Client.Timeout also covers the body read.
	p := &ManifestProvider{Client: &http.Client{Timeout: 10 * time.Millisecond}}
	rel := &updater.Release{
		Version:  "0.2.0",
		Artifact: updater.Artifact{Filename: "wisp.tar.gz", Size: int64(len(payload))},
		Metadata: map[string]any{downloadURLKey: srv.URL},
	}
	var buf bytes.Buffer
	if err := p.Download(context.Background(), rel, &buf, nil); err != nil {
		t.Fatal(err)
	}
	if buf.String() != payload {
		t.Fatalf("downloaded %q, want %q", buf.String(), payload)
	}
}

// TestManifestProviderLive checks the real moving unstable release.
// Skipped unless WISP_LIVE_UPDATE=1.
func TestManifestProviderLive(t *testing.T) {
	if os.Getenv("WISP_LIVE_UPDATE") == "" {
		t.Skip("set WISP_LIVE_UPDATE=1 to check the real GitHub releases")
	}
	p := NewManifestProvider(Repository, func() string { return "unstable" })
	rel, err := p.Check(context.Background(), updater.CheckRequest{
		CurrentVersion: "0.0.0",
		Platform:       runtime.GOOS,
		Arch:           runtime.GOARCH,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rel == nil {
		t.Fatal("expected the unstable release to be newer than 0.0.0")
	}
	if rel.Verification == nil || len(rel.Verification.Digest) != 32 {
		t.Fatalf("expected a sha256 digest, got %+v", rel.Verification)
	}
	t.Logf("release %s: %s (%d bytes)", rel.Version, rel.Artifact.Filename, rel.Artifact.Size)
}
