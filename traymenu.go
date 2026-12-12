package main

import (
	"fmt"
	"log"
	"math"

	"github.com/wailsapp/wails/v3/pkg/application"

	"wisp/internal/hue"
)

type trayActions struct {
	openWindow func()
	quit       func()
}

// buildUnpairedMenu is the minimal menu shown before pairing.
func buildUnpairedMenu(app *application.App, actions trayActions) *application.Menu {
	menu := app.NewMenu()
	menu.Add("Wisp — not paired").SetEnabled(false)
	menu.AddSeparator()
	menu.Add("Set up Wisp…").OnClick(func(*application.Context) { actions.openWindow() })
	menu.Add("Quit Wisp").OnClick(func(*application.Context) { actions.quit() })
	return menu
}

// buildWaitingMenu is shown while a paired Bridge's key is waiting for the
// desktop keychain (usually during login).
func buildWaitingMenu(app *application.App, actions trayActions) *application.Menu {
	menu := app.NewMenu()
	menu.Add("Wisp — waiting for Bridge key").SetEnabled(false)
	menu.AddSeparator()
	menu.Add("Open Wisp…").OnClick(func(*application.Context) { actions.openWindow() })
	menu.Add("Quit Wisp").OnClick(func(*application.Context) { actions.quit() })
	return menu
}

func roomSupports(lights []hue.Light) (dim, temp, col bool) {
	for _, l := range lights {
		if l.SupportsDimming() {
			dim = true
		}
		if l.SupportsTemp() {
			temp = true
		}
		if l.SupportsColor() {
			col = true
		}
	}
	return
}

func roomStateLabel(st RoomState) string {
	if !st.On {
		return "off"
	}
	if st.HasBrightness {
		return fmt.Sprintf("on · %.0f%%", st.Brightness)
	}
	return "on"
}

func nearestIndexPresetBrightness(b float64) int {
	best := 0
	bestD := math.Inf(1)
	for i, p := range hue.BrightnessPresets {
		if d := math.Abs(p - b); d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// buildTrayMenu builds the full tray menu from current hub state.
// It is rebuilt (SetMenu) on every debounced state change, so checked
// states are computed fresh here — no reliance on native radio groups.
func buildTrayMenu(app *application.App, hub *Hub, actions trayActions) *application.Menu {
	menu := app.NewMenu()
	rooms := hub.Rooms()
	defRoom, hasDef := hub.DefaultRoom()
	connected := hub.Connected()

	// Header: default room + connection status.
	switch {
	case !hasDef:
		menu.Add("Wisp — no rooms found").SetEnabled(false)
	case !connected:
		menu.Add(fmt.Sprintf("%s · reconnecting…", defRoom.Metadata.Name)).SetEnabled(false)
	default:
		menu.Add(fmt.Sprintf("%s · %s", defRoom.Metadata.Name, roomStateLabel(hub.StateOf(defRoom)))).SetEnabled(false)
	}
	menu.AddSeparator()

	// Default-room toggle (first actionable item).
	if hasDef {
		st := hub.StateOf(defRoom)
		verb := "Turn on"
		if st.On {
			verb = "Turn off"
		}
		menu.AddCheckbox(fmt.Sprintf("%s %s", verb, defRoom.Metadata.Name), st.On).SetEnabled(connected).
			OnClick(func(*application.Context) {
				if err := hub.ToggleRoom(defRoom.ID); err != nil {
					log.Printf("wisp: toggle default room: %v", err)
				}
			})
		menu.AddSeparator()
	}

	// Favourites first.
	var favs []hue.Room
	for _, r := range rooms {
		if hub.IsFavourite(r.ID) {
			favs = append(favs, r)
		}
	}
	for _, room := range favs {
		st := hub.StateOf(room)
		item := menu.AddCheckbox("★ "+room.Metadata.Name, st.On).SetEnabled(connected)
		roomID := room.ID
		item.OnClick(func(*application.Context) {
			if err := hub.ToggleRoom(roomID); err != nil {
				log.Printf("wisp: toggle favourite %s: %v", roomID, err)
			}
		})
	}
	if len(favs) > 0 {
		menu.AddSeparator()
	}

	// All rooms submenu.
	if len(rooms) > 0 {
		allRooms := menu.AddSubmenu("All Rooms")
		for _, room := range rooms {
			st := hub.StateOf(room)
			lights := hub.RoomLights(room)
			dim, temp, col := roomSupports(lights)
			isDef := hasDef && room.ID == defRoom.ID

			sub := allRooms.AddSubmenu(fmt.Sprintf("%s — %s", room.Metadata.Name, roomStateLabel(st)))
			roomID := room.ID

			onItem := sub.AddCheckbox("On / Off", st.On).SetEnabled(connected)
			onItem.OnClick(func(*application.Context) {
				if err := hub.ToggleRoom(roomID); err != nil {
					log.Printf("wisp: toggle room: %v", err)
				}
			})

			if dim {
				briMenu := sub.AddSubmenu("Brightness")
				cur := -1
				if st.HasBrightness {
					cur = nearestIndexPresetBrightness(st.Brightness)
				}
				for i, p := range hue.BrightnessPresets {
					pct := p
					item := briMenu.AddRadio(fmt.Sprintf("%.0f%%", p), i == cur).SetEnabled(connected)
					item.OnClick(func(*application.Context) {
						if err := hub.SetRoom(roomID, hue.BrightnessPatch(pct)); err != nil {
							log.Printf("wisp: set brightness: %v", err)
						}
					})
				}
			}

			if temp {
				tempMenu := sub.AddSubmenu("Colour temperature")
				curMirek := st.Mirek
				best := -1
				bestD := math.Inf(1)
				for i, p := range hue.TempPresets {
					if d := math.Abs(float64(hue.KelvinToMirek(p.Kelvin) - curMirek)); d < bestD {
						best, bestD = i, d
					}
				}
				for i, p := range hue.TempPresets {
					preset := p
					item := tempMenu.AddRadio(fmt.Sprintf("%dK · %s", p.Kelvin, p.Name), i == best).SetEnabled(connected)
					item.OnClick(func(*application.Context) {
						if err := hub.SetRoom(roomID, hue.MirekPatch(hue.KelvinToMirek(preset.Kelvin))); err != nil {
							log.Printf("wisp: set temp: %v", err)
						}
					})
				}
			}

			if col {
				colorMenu := sub.AddSubmenu("Colour")
				for _, preset := range hue.ColourPresets {
					preset := preset
					item := colorMenu.Add(preset.Name).SetEnabled(connected)
					item.OnClick(func(*application.Context) {
						x, y := hue.RGBToXY(preset.R, preset.G, preset.B, roomGamut(hub, roomID))
						if err := hub.SetRoom(roomID, hue.ColorPatch(x, y, roomGamut(hub, roomID))); err != nil {
							log.Printf("wisp: set colour: %v", err)
						}
					})
				}
			}

			sub.AddSeparator()
			favItem := sub.AddCheckbox("★ Favourite", hub.IsFavourite(roomID))
			favItem.OnClick(func(*application.Context) {
				if err := hub.ToggleFavourite(roomID); err != nil {
					log.Printf("wisp: toggle favourite %s: %v", roomID, err)
				}
			})
			defItem := sub.AddCheckbox("Default room", isDef)
			defItem.OnClick(func(*application.Context) {
				if err := hub.SetDefaultRoom(roomID); err != nil {
					log.Printf("wisp: set default room %s: %v", roomID, err)
				}
			})
		}
		menu.AddSeparator()
	}

	// Master actions.
	hasLights := len(rooms) > 0 || len(hub.Lights()) > 0
	menu.Add("All lights on").SetEnabled(connected && hasLights).
		OnClick(func(*application.Context) {
			if err := hub.SetAll(true); err != nil {
				log.Printf("wisp: all on: %v", err)
			}
		})
	menu.Add("All lights off").SetEnabled(connected && hasLights).
		OnClick(func(*application.Context) {
			if err := hub.SetAll(false); err != nil {
				log.Printf("wisp: all off: %v", err)
			}
		})

	menu.AddSeparator()
	menu.Add("Open Wisp").OnClick(func(*application.Context) { actions.openWindow() })
	menu.Add("Quit Wisp").OnClick(func(*application.Context) { actions.quit() })
	return menu
}
