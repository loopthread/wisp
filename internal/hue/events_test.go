package hue

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamEventsDecodesClipV2ArrayFrames(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/eventstream/clip/v2" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("hue-application-key"); got != "test-key" {
			t.Errorf("application key = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: [{\"id\":\"e1\",\"type\":\"update\",\"data\":[{\"id\":\"light-1\",\"type\":\"light\",\"on\":{\"on\":true}}]},\n")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"e2\",\"type\":\"update\",\"data\":[{\"id\":\"grouped-1\",\"type\":\"grouped_light\",\"on\":{\"on\":false}}]}]\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}))
	t.Cleanup(server.Close)

	client := NewClient(strings.TrimPrefix(server.URL, "https://"), "test-key", CertificateFingerprint(server.Certificate()))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var batches []EventBatch
	connected := false
	err := client.StreamEvents(ctx, func(batch EventBatch) {
		batches = append(batches, batch)
	}, func() { connected = true })
	if err != nil {
		t.Fatal(err)
	}
	if !connected {
		t.Fatal("onConnect was not called")
	}
	if len(batches) != 2 {
		t.Fatalf("got %d batches, want 2: %+v", len(batches), batches)
	}
	if batches[0].ID != "e1" || batches[1].ID != "e2" {
		t.Fatalf("unexpected batch IDs: %+v", batches)
	}
	if len(batches[0].Data) != 1 || len(batches[1].Data) != 1 {
		t.Fatalf("unexpected batch data: %+v", batches)
	}
}

func TestStreamEventsRejectsMalformedPayload(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: [{not json}]\n\n")
	}))
	t.Cleanup(server.Close)
	client := NewClient(strings.TrimPrefix(server.URL, "https://"), "test-key", CertificateFingerprint(server.Certificate()))
	if err := client.StreamEvents(context.Background(), func(EventBatch) {}, nil); err == nil {
		t.Fatal("expected malformed event payload to return an error")
	}
}
