package hue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Pair polls the Bridge's authenticate endpoint until the user presses
// the link button (error 101 = not pressed yet) or timeout elapses,
// then returns the application key (username).
//
// Note: "generateclientkey" must be omitted — the Bridge rejects an
// explicit false (verified live against a BSB002).
func Pair(ctx context.Context, host string, timeout time.Duration) (string, error) {
	client := insecureHTTPClient()
	client.Timeout = 10 * time.Second
	url := "https://" + host + "/api"
	payload, _ := json.Marshal(map[string]string{"devicetype": "wisp#desktop"})

	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		if time.Now().After(deadline) {
			if lastErr != nil {
				return "", fmt.Errorf("timed out waiting for link button: %w", lastErr)
			}
			return "", fmt.Errorf("timed out waiting for link button")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}

		var replies []struct {
			Success *struct {
				Username string `json:"username"`
			} `json:"success"`
			Error *struct {
				Type        int    `json:"type"`
				Description string `json:"description"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &replies); err != nil || len(replies) == 0 {
			lastErr = fmt.Errorf("unexpected pairing response: %s", body)
			continue
		}
		if replies[0].Success != nil && replies[0].Success.Username != "" {
			return replies[0].Success.Username, nil
		}
		if replies[0].Error != nil && replies[0].Error.Type == 101 {
			lastErr = fmt.Errorf("link button not pressed")
			continue
		}
		if replies[0].Error != nil {
			return "", fmt.Errorf("pairing failed: %s", replies[0].Error.Description)
		}
	}
}
