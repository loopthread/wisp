package main

import (
	"log"
	"net"
	"net/http"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// claimSingleInstance ensures only one Wisp process runs at a time.
// The first instance listens on a fixed loopback port; a second launch
// signals it to show its window and then exits.
func claimSingleInstance(addr string, onShow func()) (cleanup func(), isFirst bool) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		client := &http.Client{Timeout: 2 * time.Second}
		if resp, err := client.Get("http://" + addr + "/show"); err == nil {
			resp.Body.Close()
			log.Printf("wisp: another instance is already running; asked it to show its window")
		} else {
			log.Printf("wisp: port %s busy but no instance responded: %v", addr, err)
		}
		return nil, false
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/show", func(w http.ResponseWriter, _ *http.Request) {
		application.InvokeSync(onShow)
		w.WriteHeader(http.StatusOK)
	})
	go func() { _ = http.Serve(ln, mux) }()
	return func() { _ = ln.Close() }, true
}
