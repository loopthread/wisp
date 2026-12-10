package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const singleInstanceToken = "wisp-instance-v1"

// claimSingleInstance ensures only one Wisp process runs at a time. If the
// fixed port is occupied by an unrelated process, Wisp continues without the
// secondary-instance listener instead of silently exiting.
func claimSingleInstance(addr string, onShow func()) (cleanup func(), isFirst bool) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, healthErr := client.Get("http://" + addr + "/health")
		if healthErr == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && resp.Header.Get("X-Wisp-Instance") == singleInstanceToken {
				req, requestErr := http.NewRequest(http.MethodPost, "http://"+addr+"/show", nil)
				if requestErr == nil {
					if showResp, showErr := client.Do(req); showErr == nil {
						showResp.Body.Close()
						log.Printf("wisp: another instance is already running; asked it to show its window")
					} else {
						log.Printf("wisp: another instance is already running but could not be signalled: %v", showErr)
					}
				}
				return func() {}, false
			}
		}
		log.Printf("wisp: port %s is busy but no Wisp instance responded; continuing without single-instance locking", addr)
		return func() {}, true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Wisp-Instance", singleInstanceToken)
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "wisp\n")
	})
	mux.HandleFunc("/show", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		application.InvokeSync(onShow)
		w.WriteHeader(http.StatusOK)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	go func() { _ = server.Serve(ln) }()
	return func() { _ = server.Close() }, true
}
