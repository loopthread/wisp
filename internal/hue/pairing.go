package hue

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type tofuTransport struct {
	base        *http.Transport
	mu          sync.Mutex
	fingerprint string
}

func (t *tofuTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		resp.Body.Close()
		return nil, fmt.Errorf("bridge did not present a TLS certificate")
	}
	fingerprint := CertificateFingerprint(resp.TLS.PeerCertificates[0])
	t.mu.Lock()
	if t.fingerprint == "" {
		t.fingerprint = fingerprint
	} else if subtle.ConstantTimeCompare([]byte(t.fingerprint), []byte(fingerprint)) != 1 {
		t.mu.Unlock()
		resp.Body.Close()
		return nil, fmt.Errorf("bridge certificate changed during pairing")
	}
	t.mu.Unlock()
	return resp, nil
}

func (t *tofuTransport) capturedFingerprint() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fingerprint
}

// Pair polls the Bridge's authenticate endpoint until the user presses
// the link button (error 101 = not pressed yet) or timeout elapses. It
// returns the application key and the Bridge certificate fingerprint to
// persist for all subsequent connections.
//
// Note: "generateclientkey" must be omitted — the Bridge rejects an
// explicit false (verified live against a BSB002).
func Pair(ctx context.Context, host string, timeout time.Duration) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	transport := &tofuTransport{base: &http.Transport{
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // TOFU is pinned below before credentials are trusted.
		TLSHandshakeTimeout: 10 * time.Second,
	}}
	client := &http.Client{Transport: transport}
	url := "https://" + host + "/api"
	payload, _ := json.Marshal(map[string]string{"devicetype": "wisp#desktop"})

	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			var body []byte
			body, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil {
				var replies []struct {
					Success *struct {
						Username string `json:"username"`
					} `json:"success"`
					Error *struct {
						Type        int    `json:"type"`
						Description string `json:"description"`
					} `json:"error"`
				}
				if decodeErr := json.Unmarshal(body, &replies); decodeErr != nil || len(replies) == 0 {
					lastErr = fmt.Errorf("unexpected pairing response: %s", body)
				} else if replies[0].Success != nil && replies[0].Success.Username != "" {
					fingerprint := transport.capturedFingerprint()
					if fingerprint == "" {
						return "", "", fmt.Errorf("bridge certificate fingerprint was not captured")
					}
					return replies[0].Success.Username, fingerprint, nil
				} else if replies[0].Error != nil && replies[0].Error.Type == 101 {
					lastErr = fmt.Errorf("link button not pressed")
				} else if replies[0].Error != nil {
					return "", "", fmt.Errorf("pairing failed: %s", replies[0].Error.Description)
				} else {
					lastErr = fmt.Errorf("unexpected pairing response: %s", body)
				}
			} else {
				lastErr = err
			}
		} else {
			lastErr = err
		}

		select {
		case <-ctx.Done():
			if lastErr != nil {
				return "", "", fmt.Errorf("timed out waiting for link button: %w", lastErr)
			}
			return "", "", fmt.Errorf("timed out waiting for link button")
		case <-time.After(2 * time.Second):
		}
	}
}
