package hue

import (
	"os"
	"testing"
	"time"
)

// TestDiscoverLive hits the real LAN. Skipped unless WISP_LIVE_DISCOVER=1.
func TestDiscoverLive(t *testing.T) {
	if os.Getenv("WISP_LIVE_DISCOVER") == "" {
		t.Skip("set WISP_LIVE_DISCOVER=1 to run against the real LAN")
	}
	bridges, err := Discover(6 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bridges {
		t.Logf("found: name=%q host=%s ip=%s port=%d bridgeid=%s model=%s",
			b.Name, b.Host, b.IP, b.Port, b.BridgeID, b.ModelID)
	}
	if len(bridges) == 0 {
		t.Fatal("no bridges discovered on the LAN")
	}
}
