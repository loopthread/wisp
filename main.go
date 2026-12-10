package main

// Wisp — a small glowing wisp for controlling Philips Hue lights:
// live Hue state (hub + SSE), full tray menu, dynamic tray icon, and
// window controls (services in wispservice.go).

import (
	"context"
	"embed"
	"image/color"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"wisp/internal/hue"
	"wisp/internal/store"
	"wisp/internal/tray"
)

//go:embed all:frontend/dist
var assets embed.FS

// x-release-please-version (release-please keeps this in sync with the tag)
var appVersion = "0.1.0"

var logFilePath string

// setupLogging mirrors log output to a file in the config dir
// (in addition to stderr) and returns its path.
func setupLogging() string {
	dir, err := store.ConfigDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(dir, "wisp.log")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("wisp: cannot open log file: %v", err)
		return ""
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return p
}

var paleOff = color.RGBA{R: 150, G: 155, B: 165, A: 255}

// runtime owns the live pieces: window, tray, hub/controller lifecycle.
type runtime struct {
	app     *application.App
	window  *application.WebviewWindow
	tray    *application.SystemTray
	service *WispService

	mu        sync.Mutex
	hub       *Hub
	cancel    context.CancelFunc
	lastCol   color.RGBA
	lastBri   float64
	hasLast   bool
	flickerOn bool
}

func (r *runtime) actions() trayActions {
	return trayActions{
		openWindow: func() { r.window.Show().Focus() },
		quit:       func() { r.app.Quit() },
	}
}

// bootstrap starts (or restarts) live control for a paired Bridge.
func (r *runtime) bootstrap(host, bridgeID string) {
	key := os.Getenv("WISP_HUE_KEY")
	if key == "" {
		k, err := store.LoadKey(bridgeID)
		if err != nil {
			log.Printf("wisp: bootstrap: load key: %v", err)
			return
		}
		key = k
	}
	cfg, _ := store.LoadConfig()

	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
	}
	hub := NewHub(hue.NewClient(host, key), cfg)
	ctx, cancel := context.WithCancel(context.Background())
	r.hub = hub
	r.cancel = cancel
	r.mu.Unlock()

	hub.OnChange = func() { r.refreshTray() }
	r.service.setHub(hub)
	go hub.Run(ctx)
	r.refreshTray()
	log.Printf("wisp: live control bootstrapped for %s", host)
}

// teardown stops live control (bridge forgotten).
func (r *runtime) teardown() {
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.hub = nil
	r.mu.Unlock()
	r.tray.SetMenu(buildUnpairedMenu(r.app, r.actions()))
	r.tray.SetIcon(tray.RenderOrb(64, paleOff, 0.12))
}

// refreshTray rebuilds the tray menu + icon from hub state.
func (r *runtime) refreshTray() {
	r.mu.Lock()
	hub := r.hub
	r.mu.Unlock()
	if hub == nil {
		return
	}
	r.tray.SetMenu(buildTrayMenu(r.app, hub, r.actions()))

	// Icon from the default room's average state.
	col, bri, anyOn := paleOff, 0.12, false
	if def, ok := hub.DefaultRoom(); ok {
		col, bri, anyOn = hue.AverageLights(hub.RoomLights(def))
	}
	if !anyOn {
		col, bri = paleOff, 0.12
	}
	r.mu.Lock()
	r.lastCol, r.lastBri, r.hasLast = col, bri, true
	r.mu.Unlock()
	r.tray.SetIcon(tray.RenderOrb(64, col, bri))
}

// flickerLoop swaps icon brightness while disconnected.
func (r *runtime) flickerLoop() {
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		r.mu.Lock()
		hub := r.hub
		hasLast, col, bri := r.hasLast, r.lastCol, r.lastBri
		r.mu.Unlock()
		if hub == nil || hub.Connected() || !hasLast {
			continue
		}
		r.mu.Lock()
		r.flickerOn = !r.flickerOn
		phase := r.flickerOn
		r.mu.Unlock()
		b := bri
		if phase {
			b = 0.12
		}
		r.tray.SetIcon(tray.RenderOrb(64, col, b))
	}
}

func main() {
	logFilePath = setupLogging()

	service := NewWispService()

	app := application.New(application.Options{
		Name:        "Wisp",
		Description: "A small glowing wisp for controlling Philips Hue lights",
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			// Hiding the window must not terminate the app.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
			ActivationPolicy: application.ActivationPolicyAccessory,
		},
	})

	winW, winH := 860, 600
	if v, err := strconv.Atoi(os.Getenv("WISP_WINDOW_WIDTH")); err == nil && v > 0 {
		winW = v
	}
	if v, err := strconv.Atoi(os.Getenv("WISP_WINDOW_HEIGHT")); err == nil && v > 0 {
		winH = v
	}
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Wisp",
		Width:            winW,
		Height:           winH,
		MinWidth:         480,
		MinHeight:        420,
		BackgroundColour: application.NewRGB(10, 12, 18),
		URL:              "/",
	})
	// Close = hide to tray. Quit lives in the tray menu.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	// Single instance: a second launch asks this one to show its
	// window, then exits.
	cleanup, first := claimSingleInstance("127.0.0.1:47821", func() {
		window.Show().Focus()
	})
	if !first {
		os.Exit(0)
	}
	defer cleanup()

	t := app.SystemTray.New()
	// NB: do NOT defer t.Destroy() — Wails destroys the tray manager on
	// shutdown; destroying again panics ("close of closed channel", v3.1.0).
	t.SetTooltip("Wisp")
	t.SetIcon(tray.RenderOrb(64, paleOff, 0.12))

	r := &runtime{app: app, window: window, tray: t, service: service}
	service.OnPaired = func(host, bridgeID string) { r.bootstrap(host, bridgeID) }
	service.OnForgotten = func() { r.teardown() }

	t.SetMenu(buildUnpairedMenu(app, r.actions()))
	// Tray click toggles the main window anchored at the tray icon
	// (hides again when it loses focus). Right-click opens the menu
	// where the OS distinguishes the buttons (Windows/Linux).
	t.AttachWindow(window).WindowOffset(5)
	t.OnRightClick(func() { t.ShowMenu() })

	if host, bridgeID, _, configured := bridgeTarget(); configured {
		r.bootstrap(host, bridgeID)
	} else {
		log.Printf("wisp: not paired yet (open Wisp to set up)")
	}
	go r.flickerLoop()

	log.Printf("wisp: starting")
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
