package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

const (
	defaultBaseURL = "https://api.github.com"
	// Repository is the GitHub repository releases are read from.
	Repository = "loopthread/wisp"

	downloadURLKey = "downloadURL"
)

// ManifestProvider resolves updates from Wisp's manifest.json release
// asset. Channel selects the release to read: "unstable" reads the moving
// unstable prerelease, anything else reads the latest stable release.
type ManifestProvider struct {
	Repository string
	Channel    func() string
	BaseURL    string
	Client     *http.Client

	// ForceCheck reports an explicit channel switch that is waiting for its
	// first successful check. While it is set, the target channel's newest
	// release is offered even when SemVer treats it as a downgrade.
	ForceCheck func() bool
	// ConsumeForce clears the switch after Check has reached a decision.
	ConsumeForce func()
	// AppImage reports whether the running Linux executable is inside an
	// AppImage mount. Nil checks the APPIMAGE/APPDIR variables set by the
	// AppImage runtime.
	AppImage func() bool
}

// runningFromAppImage mirrors the Wails updater's detection: $APPIMAGE points
// at the AppImage file and $APPDIR is its mount, so the executable must live
// under that mount.
func runningFromAppImage() bool {
	img, mount := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
	if img == "" || mount == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.HasPrefix(filepath.Clean(exe), filepath.Clean(mount)+string(os.PathSeparator))
}

func (p *ManifestProvider) runningAppImage() bool {
	if p.AppImage != nil {
		return p.AppImage()
	}
	return runningFromAppImage()
}

// NewManifestProvider returns a provider for repo. channel is consulted on
// every check so a settings change takes effect without a restart.
func NewManifestProvider(repo string, channel func() string) *ManifestProvider {
	return &ManifestProvider{Repository: repo, Channel: channel}
}

// Name identifies the provider in updater events and errors.
func (p *ManifestProvider) Name() string { return "wisp-manifest" }

func (p *ManifestProvider) baseURL() string {
	if p.BaseURL != "" {
		return strings.TrimRight(p.BaseURL, "/")
	}
	return defaultBaseURL
}

func (p *ManifestProvider) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// downloadClient clones the configured client without its overall timeout:
// http.Client.Timeout also bounds reading the response body, which would
// abort any download that takes longer than the API timeout. The download is
// already bounded by the context supplied to Download.
func (p *ManifestProvider) downloadClient() *http.Client {
	if p.Client == nil {
		return &http.Client{}
	}
	clone := *p.Client
	clone.Timeout = 0
	return &clone
}

func (p *ManifestProvider) channel() string {
	if p.Channel != nil && p.Channel() == "unstable" {
		return "unstable"
	}
	return "stable"
}

func (p *ManifestProvider) releaseURL() string {
	if p.channel() == "unstable" {
		return fmt.Sprintf("%s/repos/%s/releases/tags/unstable", p.baseURL(), p.Repository)
	}
	return fmt.Sprintf("%s/repos/%s/releases/latest", p.baseURL(), p.Repository)
}

func (p *ManifestProvider) consumeForce() {
	if p.ConsumeForce != nil {
		p.ConsumeForce()
	}
}

// githubRelease is the subset of the GitHub releases API we use.
type githubRelease struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	Assets  []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r *githubRelease) assetURL(name string) (string, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL, true
		}
	}
	return "", false
}

// Check reads the channel's manifest and returns the release for this
// platform when it is newer than the running version. An explicit channel
// switch may offer the target channel's newest build even when SemVer treats
// it as a downgrade.
func (p *ManifestProvider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	var rel githubRelease
	if err := p.getJSON(ctx, p.releaseURL(), &rel); err != nil {
		return nil, err
	}
	manifestURL, ok := rel.assetURL(ManifestAsset)
	if !ok {
		return nil, fmt.Errorf("release %q has no %s", rel.TagName, ManifestAsset)
	}
	data, err := p.getBytes(ctx, manifestURL)
	if err != nil {
		return nil, err
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("release %q: %w", rel.TagName, err)
	}
	force := p.ForceCheck != nil && p.ForceCheck()
	if current := strings.TrimSpace(req.CurrentVersion); current != "" {
		switch CompareVersions(manifest.Version, current) {
		case 0:
			p.consumeForce()
			return nil, nil
		case -1:
			if !force {
				p.consumeForce()
				return nil, nil
			}
		}
	}

	name, ok := AssetNameFor(manifest.Version, p.channel(), req.Platform, req.Arch, p.runningAppImage())
	if !ok {
		return nil, fmt.Errorf("no update target for %s/%s on channel %s", req.Platform, req.Arch, p.channel())
	}
	asset, ok := manifest.AssetByName(name)
	if !ok {
		return nil, fmt.Errorf("manifest %s has no asset %s", manifest.Version, name)
	}
	downloadURL, ok := rel.assetURL(name)
	if !ok {
		return nil, fmt.Errorf("release %q has no asset %s", rel.TagName, name)
	}
	if asset.Size <= 0 {
		return nil, fmt.Errorf("asset %s has an invalid size", name)
	}
	digest, err := hex.DecodeString(asset.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return nil, fmt.Errorf("asset %s has an invalid sha256", name)
	}
	p.consumeForce()

	return &updater.Release{
		Version:     strings.TrimPrefix(manifest.Version, "v"),
		Channel:     manifest.Channel,
		Name:        "Wisp " + manifest.Version,
		Notes:       strings.TrimSpace(rel.Body),
		PublishedAt: manifest.PublishedAt,
		Artifact: updater.Artifact{
			Filename: name,
			Filetype: artifactFiletype(name),
			Size:     asset.Size,
			Platform: req.Platform,
			Arch:     req.Arch,
		},
		Verification: &updater.Verification{
			DigestAlgo: "sha256",
			Digest:     digest,
		},
		Metadata: map[string]any{downloadURLKey: downloadURL},
	}, nil
}

func artifactFiletype(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".appimage"):
		return "AppImage"
	case strings.HasSuffix(lower, ".exe"):
		return "exe"
	case strings.HasSuffix(lower, ".dmg"):
		return "dmg"
	}
	return ""
}

// Download streams the release artifact selected by Check.
func (p *ManifestProvider) Download(ctx context.Context, rel *updater.Release, dst io.Writer, onProgress func(written, total int64)) error {
	url, _ := rel.Metadata[downloadURLKey].(string)
	if url == "" {
		return fmt.Errorf("update %s has no download URL", rel.Version)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := p.downloadClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", rel.Artifact.Filename, resp.StatusCode)
	}

	total := rel.Artifact.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	var body io.Reader = resp.Body
	if total > 0 {
		// Read at most one byte past the expected size so an oversized
		// response fails the size check instead of filling the disk.
		body = io.LimitReader(resp.Body, total+1)
	}
	written, err := io.Copy(&progressWriter{dst: dst, total: total, onProgress: onProgress}, body)
	if err != nil {
		return err
	}
	if total > 0 && written != total {
		return fmt.Errorf("download %s: got %d bytes, want %d", rel.Artifact.Filename, written, total)
	}
	return nil
}

type progressWriter struct {
	dst        io.Writer
	total      int64
	written    int64
	onProgress func(written, total int64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.written += int64(n)
	if w.onProgress != nil {
		w.onProgress(w.written, w.total)
	}
	return n, err
}

func (p *ManifestProvider) getJSON(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := p.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s: HTTP %d: %s", url, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func (p *ManifestProvider) getBytes(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}
