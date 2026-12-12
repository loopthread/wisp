package main

// Wisp — a small glowing wisp for controlling Philips Hue lights:
// live Hue state (hub + SSE), full tray menu, dynamic tray icon, and
// window controls (services in wispservice.go).

import (
	"context"
	"fmt"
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
	"github.com/wailsapp/wails/v3/pkg/updater"

	"wisp/internal/hue"
	"wisp/internal/store"
	"wisp/internal/tray"
	"wisp/internal/update"
)

var appVersion = "0.1.0" // x-release-please-version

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

var paleOff = color.RGBA{R: 132, G: 151, B: 168, A: 255}

// runtime owns the live pieces: window, tray, hub/controller lifecycle.
type runtime struct {
	app     *application.App
	window  *application.WebviewWindow
	tray    *application.SystemTray
	service *WispService

	mu         sync.Mutex
	hub        *Hub
	cancel     context.CancelFunc
	generation uint64
	lastCol    color.RGBA
	lastBri    float64
	hasLast    bool
	flickerOn  bool
}

func (r *runtime) actions() trayActions {
	return trayActions{
		openWindow: func() { r.window.Show().Focus() },
		quit:       func() { r.app.Quit() },
	}
}

// bootstrap starts (or restarts) live control for a paired Bridge.
func (r *runtime) bootstrap(host, bridgeID, fingerprint string) error {
	if fingerprint == "" {
		return fmt.Errorf("bridge certificate pin is missing; pair again")
	}

	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.hub != nil {
		r.hub.client.CloseIdleConnections()
	}
	r.hub = nil
	r.generation++
	generation := r.generation
	r.tray.SetMenu(buildUnpairedMenu(r.app, r.actions()))
	r.tray.SetIcon(tray.RenderMark(64, paleOff, 0.12))
	r.mu.Unlock()
	r.service.setHub(nil)
	r.service.setBridgeIdentity("", "")

	key := os.Getenv("WISP_HUE_KEY")
	if key == "" {
		loaded, err := store.LoadKey(bridgeID)
		if err != nil {
			return fmt.Errorf("load bridge key: %w", err)
		}
		key = loaded
	}
	cfg, err := store.LoadConfig()
	if err != nil {
		return fmt.Errorf("load bridge config: %w", err)
	}

	hub := NewHub(hue.NewClient(host, key, fingerprint), cfg)
	ctx, cancel := context.WithCancel(context.Background())
	hub.OnChange = func() { r.refreshTrayFor(generation, hub) }

	r.mu.Lock()
	r.hub = hub
	r.cancel = cancel
	r.mu.Unlock()
	r.service.setHub(hub)
	r.service.setBridgeIdentity(host, bridgeID)
	go hub.Run(ctx)
	r.refreshTrayFor(generation, hub)
	log.Printf("wisp: live control bootstrapped for %s", host)
	return nil
}

// teardown stops live control (bridge forgotten).
func (r *runtime) teardown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.hub != nil {
		r.hub.client.CloseIdleConnections()
	}
	r.hub = nil
	r.hasLast = false
	r.tray.SetMenu(buildUnpairedMenu(r.app, r.actions()))
	r.tray.SetIcon(tray.RenderMark(64, paleOff, 0.12))
}

// refreshTrayFor rebuilds the tray only if generation still owns the runtime.
func (r *runtime) refreshTrayFor(generation uint64, hub *Hub) {
	if hub == nil {
		return
	}
	menu := buildTrayMenu(r.app, hub, r.actions())

	col, bri, anyOn := paleOff, 0.12, false
	if def, ok := hub.DefaultRoom(); ok {
		col, bri, anyOn = hue.AverageLights(hub.RoomLights(def))
	}
	if !anyOn {
		col, bri = paleOff, 0.12
	}
	icon := tray.RenderMark(64, col, bri)

	r.mu.Lock()
	defer r.mu.Unlock()
	if generation != r.generation || r.hub != hub {
		return
	}
	r.lastCol, r.lastBri, r.hasLast = col, bri, true
	r.tray.SetMenu(menu)
	r.tray.SetIcon(icon)
}

// flickerLoop swaps icon brightness while disconnected.
func (r *runtime) flickerLoop() {
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		r.mu.Lock()
		hub := r.hub
		generation := r.generation
		hasLast, col, bri := r.hasLast, r.lastCol, r.lastBri
		if hub == nil || generation != r.generation || hub.Connected() || !hasLast {
			r.mu.Unlock()
			continue
		}
		r.flickerOn = !r.flickerOn
		phase := r.flickerOn
		if phase {
			bri = 0.12
		}
		r.tray.SetIcon(tray.RenderMark(64, col, bri))
		r.mu.Unlock()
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

	service.setUpdater(app.Updater)
	provider := update.NewManifestProvider(update.Repository, service.updateChannel)
	provider.ForceCheck = service.forceNextUpdateCheck
	provider.ConsumeForce = service.consumeUpdateForce
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: appVersion,
		Providers:      []updater.Provider{provider},
	}); err != nil {
		log.Printf("wisp: updater unavailable: %v", err)
	}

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
	t.SetIcon(tray.RenderMark(64, paleOff, 0.12))

	r := &runtime{app: app, window: window, tray: t, service: service}
	service.OnPaired = func(host, bridgeID, fingerprint string) error { return r.bootstrap(host, bridgeID, fingerprint) }
	service.OnForgotten = func() { r.teardown() }

	t.SetMenu(buildUnpairedMenu(app, r.actions()))
	// Tray click toggles the main window anchored at the tray icon
	// (hides again when it loses focus). Right-click opens the menu
	// where the OS distinguishes the buttons (Windows/Linux).
	t.AttachWindow(window).WindowOffset(5)
	t.OnRightClick(func() { t.ShowMenu() })

	if host, bridgeID, _, fingerprint, configured := bridgeTarget(); configured {
		service.setBridgeIdentity(host, bridgeID)
		if err := r.bootstrap(host, bridgeID, fingerprint); err != nil {
			log.Printf("wisp: bootstrap failed: %v", err)
		}
	} else {
		log.Printf("wisp: not paired yet (open Wisp to set up)")
	}
	go r.flickerLoop()

	log.Printf("wisp: starting")
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
