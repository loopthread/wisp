package hue

import (
	"context"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"
)

// DiscoveredBridge is a Hue Bridge found via mDNS (_hue._tcp).
type DiscoveredBridge struct {
	Name     string // e.g. "Hue Bridge - 07BE5C"
	Host     string // e.g. "ecb5fa07be5c.local"
	IP       string // IPv4 address, if resolved
	Port     int
	BridgeID string // from TXT record, e.g. "ecb5fafffe07be5c"
	ModelID  string // e.g. "BSB002" (Bridge v2)
}

// Discover browses _hue._tcp for the given duration and returns all
// Bridges found (deduplicated by Bridge ID / IP). Local-network only;
// no Philips cloud discovery endpoint is consulted.
func Discover(timeout time.Duration) ([]DiscoveredBridge, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	entries := make(chan *zeroconf.ServiceEntry)
	if err := resolver.Browse(ctx, "_hue._tcp", "local.", entries); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var bridges []DiscoveredBridge
	// Browse closes entries when ctx is cancelled. Ranging to closure also
	// drains any final sender instead of leaving it blocked after we return.
	for e := range entries {
		if e == nil {
			continue
		}
		b := DiscoveredBridge{
			Name: strings.NewReplacer("\\ ", " ", "\\-", "-").Replace(e.Instance),
			Host: strings.TrimSuffix(e.HostName, "."),
			Port: e.Port,
		}
		if len(e.AddrIPv4) > 0 {
			b.IP = e.AddrIPv4[0].String()
		}
		for _, txt := range e.Text {
			if strings.HasPrefix(txt, "bridgeid=") {
				b.BridgeID = strings.TrimPrefix(txt, "bridgeid=")
			}
			if strings.HasPrefix(txt, "modelid=") {
				b.ModelID = strings.TrimPrefix(txt, "modelid=")
			}
		}
		id := b.BridgeID
		if id == "" {
			id = b.IP + b.Host
		}
		if b.IP == "" && b.Host == "" {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		bridges = append(bridges, b)
	}
	return bridges, nil
}
