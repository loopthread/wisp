package hue

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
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
// every batch until ctx is cancelled or the stream ends. onConnect is
// called as soon as the Bridge returns successful stream headers.
func (c *Client) StreamEvents(ctx context.Context, handler func(EventBatch), onConnect func()) error {
	url := "https://" + c.host + "/eventstream/clip/v2"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("hue-application-key", c.key)
	req.Header.Set("Accept", "text/event-stream")

	// No client Timeout here: the stream is long-lived and governed by ctx.
	streamClient := &http.Client{Transport: c.http.Transport}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &httpError{Status: resp.Status, Path: "/eventstream/clip/v2"}
	}
	if onConnect != nil {
		onConnect()
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var dataLines []string
	flush := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		if strings.TrimSpace(payload) == "" {
			return nil
		}

		var batches []EventBatch
		if strings.HasPrefix(strings.TrimSpace(payload), "[") {
			if err := json.Unmarshal([]byte(payload), &batches); err != nil {
				return fmt.Errorf("decode event stream array: %w", err)
			}
		} else {
			var batch EventBatch
			if err := json.Unmarshal([]byte(payload), &batch); err != nil {
				return fmt.Errorf("decode event stream batch: %w", err)
			}
			batches = append(batches, batch)
		}
		for _, batch := range batches {
			handler(batch)
		}
		return nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}

type httpError struct {
	Status string
	Path   string
}

func (e *httpError) Error() string { return e.Path + ": HTTP " + e.Status }
