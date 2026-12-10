package hue

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// EventBatch is one CLIP v2 eventstream message: a batch of changed
// resources (raw JSON, merged by the caller onto its state copies).
type EventBatch struct {
	ID   string            `json:"id"`
	Type string            `json:"type"`
	Data []json.RawMessage `json:"data"`
}

// StreamEvents opens the SSE event stream and invokes handler for
// every batch until ctx is cancelled or the stream ends.
func (c *Client) StreamEvents(ctx context.Context, handler func(EventBatch)) error {
	url := "https://" + c.host + "/eventstream/clip/v2"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("hue-application-key", c.key)
	req.Header.Set("Accept", "text/event-stream")

	// NB: no client Timeout here — the stream is long-lived and governed
	// by ctx. (c.http has a 10s timeout for ordinary requests.)
	streamClient := &http.Client{Transport: c.http.Transport}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &httpError{Status: resp.Status, Path: "/eventstream/clip/v2"}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var batch EventBatch
		if err := json.Unmarshal([]byte(payload), &batch); err != nil {
			continue // tolerate malformed/unknown lines
		}
		handler(batch)
	}
	return scanner.Err()
}

type httpError struct {
	Status string
	Path   string
}

func (e *httpError) Error() string { return e.Path + ": HTTP " + e.Status }
