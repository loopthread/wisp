package hue

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is a minimal CLIP v2 REST client. Hue Bridges use self-signed
// certificates, so Wisp pins the SHA-256 fingerprint captured at pairing time.
type Client struct {
	host string
	key  string
	http *http.Client
}

func NewClient(host, key, fingerprint string) *Client {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "https://"), "/")
	return &Client{host: host, key: key, http: pinnedHTTPClient(fingerprint)}
}

// CertificateFingerprint returns the stable SHA-256 fingerprint used for TOFU pinning.
func CertificateFingerprint(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

func pinnedHTTPClient(fingerprint string) *http.Client {
	expected := strings.ToLower(strings.TrimSpace(fingerprint))
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				// Hue certificates are self-signed. Security comes from the
				// persisted pin checked in VerifyConnection, not the system CA store.
				InsecureSkipVerify:     true, //nolint:gosec
				SessionTicketsDisabled: true,
				VerifyConnection: func(state tls.ConnectionState) error {
					if expected == "" {
						return fmt.Errorf("bridge certificate pin is missing; pair Wisp again")
					}
					if len(state.PeerCertificates) == 0 {
						return fmt.Errorf("bridge did not present a certificate")
					}
					got := CertificateFingerprint(state.PeerCertificates[0])
					if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
						return fmt.Errorf("bridge certificate changed; re-pair Wisp to trust the new certificate")
					}
					return nil
				},
			},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
	}
}

// CloseIdleConnections releases pooled sockets when a Hub is replaced.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

type apiError struct {
	Description string `json:"description"`
}

type apiList[T any] struct {
	Errors []apiError `json:"errors"`
	Data   []T        `json:"data"`
}

func getList[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	url := "https://" + c.host + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("hue-application-key", c.key)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var list apiList[T]
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", path, err)
	}
	if len(list.Errors) > 0 {
		msgs := make([]string, len(list.Errors))
		for i, e := range list.Errors {
			msgs[i] = e.Description
		}
		return nil, fmt.Errorf("%s: %s", path, strings.Join(msgs, "; "))
	}
	return list.Data, nil
}

// ListRooms returns all rooms on the Bridge.
func (c *Client) ListRooms(ctx context.Context) ([]Room, error) {
	return getList[Room](ctx, c, "/clip/v2/resource/room")
}

// ListLights returns all lights on the Bridge.
func (c *Client) ListLights(ctx context.Context) ([]Light, error) {
	return getList[Light](ctx, c, "/clip/v2/resource/light")
}

// ListDevices returns all device resources (for room -> light resolution).
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	return getList[Device](ctx, c, "/clip/v2/resource/device")
}

// GetBridge returns the Bridge resource (identity/health).
func (c *Client) GetBridge(ctx context.Context) (*Bridge, error) {
	bridges, err := getList[Bridge](ctx, c, "/clip/v2/resource/bridge")
	if err != nil {
		return nil, err
	}
	if len(bridges) == 0 {
		return nil, fmt.Errorf("bridge resource not found")
	}
	return &bridges[0], nil
}
