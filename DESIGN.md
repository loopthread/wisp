# Wisp — Design & Implementation Plan

Wisp is a small cross-platform system-tray app for controlling Philips Hue
lights. Its tray icon is a little glowing wisp whose colour/brightness
reflects the lights.

Expanded from the original sketch after a decision review. Everything in
*Decision log* is settled for MVP unless marked as a spike/risk.

## 1. Product principles

1. **Tray-first, window-second.** The 20-times-a-day actions (toggle a
   favourite room, kill all lights at 2am) must be ≤2 clicks in the tray
   menu. The window is for precise control and configuration.
2. **Local only.** No Hue account, no cloud, no internet required. The
   Bridge is discovered and controlled purely on the LAN.
3. **Quiet failure.** A dropped Bridge flickers the icon and grays the
   menu — never modal error dialogs.
4. **One Bridge, rooms-first.** Single paired Bridge. Tray granularity is
   the room; the window additionally allows full per-light control.

## 2. Decision log

| Area | Decision |
|---|---|
| Platforms | Windows + macOS + Linux. Reference daily-driver: **Linux KDE** (best-effort ports elsewhere) |
| Bridge / API | Bridge v2 only, CLIP API v2 only. No v1 fallback |
| Bridges | Single paired Bridge at a time |
| Network | Local-network only; no Hue account/cloud (data model need not preclude it, but nothing in MVP assumes it) |
| Tray entities | Rooms + their lights. **No Zones, no Scenes anywhere in MVP** |
| Favourites | Rooms only, pinned to top of tray menu. Click = toggle room |
| Tray click | Click toggles the main window anchored at the tray (Wails `AttachWindow`; hides on focus loss). Right-click opens the menu where the OS distinguishes buttons (Windows/Linux). Menu items (presets, toggles) act in the tray without opening the window; first menu item toggles the default room. *(Supersedes the earlier "click opens menu everywhere" decision — changed after Phase 0 hands-on test.)* |
| Tray control depth | Preset submenus (brightness / temp / colour). Native tray menus cannot host sliders or colour pickers |
| Window role | Config + full control: room controls **and full per-light control** (per-light sliders/picker in window only) |
| Default room | Drives tray icon (average state), menu toggle target, and window start room |
| Icon state source | Average over lights in the default room |
| Pairing | Discovery wizard: mDNS discovery → pick Bridge → "press link button" → paired (manual IP fallback) |
| Credentials | OS keychain (fallback: 0600 file with warning). Non-secret prefs in config file |
| Sync | CLIP v2 SSE event stream + 30s backstop poll; reconnect with backoff |
| Disconnected UX | Flickering icon, disabled menu items showing last-known state, auto-reconnect. No popups |
| Capability submenus | Show Colour/Temp/Brightness submenu if *any* light in the room supports it; Bridge ignores incapable lights |
| Presets | Hardcoded sensible lists (below); tick marks nearest current value. Not user-editable in MVP |
| Master actions | "All on" and "All off" in tray menu |
| Ordering | Alphabetical; favourites section first |
| Startup on login | Opt-in toggle, off by default, per-OS registration, no admin rights |
| Lifecycle | Close window = hide to tray. Quit via tray menu / window Quit (Ctrl+Q). Single-instance: relaunch focuses existing window |
| Icon rendering | Programmatically rendered orb PNGs tinted by state; disconnected = bright/dim frame swap (~1s) |
| Hotkeys / diagnostics | No global hotkeys in MVP. Logging to console (file logging deferred) |
| Distribution | Personal-first: `wails3 build` artefacts. No signing/notarisation/installers/updater in MVP (must not block them later) |
| Stack | Go 1.26+ + **Wails v3** (built-in systray — no external tray library) |

## 3. MVP scope

### In

- Discover + pair one Bridge v2 on the LAN; store application key securely.
- List rooms and lights (CLIP v2 `room`, `light`, `grouped_light`).
- Tray menu: favourites-first rooms, per-room on/off, brightness/temp/
  colour preset submenus, favourite + default-room marking, All on/off,
  Open Wisp (window), Quit.
- Window: room list + full room controls (toggle, brightness slider,
  temp slider, colour picker); per-light rows inside a room with the same
  full controls; preferences (Bridge/re-pair, favourites, default room,
  startup-on-login, about).
- Live sync (SSE + poll), dynamic icon, quiet reconnect, hide-on-close,
  single instance.

### Out (non-goals)

Scenes, Zones, multiple Bridges, Hue cloud/account, API v1, schedules,
entertainment/streaming, global hotkeys, user-editable presets, manual
room reordering, auto-update, signed installers.

## 4. UX specification

### 4.1 Tray menu

```
┌────────────────────────────────────────────┐
│ ★ Living Room           [toggle, on/off]   │  favourites first
│ ★ Kitchen               [toggle]           │
├────────────────────────────────────────────┤
│ Turn off Living Room      (default room)   │  first item = toggle default
│ ──────────────────────────────────         │
│ All Rooms ▸                                │  alphabetical
│   Bedroom   ●  75%                         │
│     ├─ Turn on/off        ✓/○              │
│     ├─ Brightness ▸  10 25 50 75✓ 100      │  if any light dimmable
│     ├─ Colour temp ▸   2200K…6500K         │  if any light supports temp
│     ├─ Colour ▸        Warm White, Red…    │  if any light supports colour
│     ├─ ─────────                           │
│     ├─ ★ Favourite                          │
│     └─ Set as default room                  │
│   Hallway  ○                               │
│   …                                        │
├────────────────────────────────────────────┤
│ All lights on                              │
│ All lights off                             │
├────────────────────────────────────────────┤
│ Open Wisp                                  │
│ Quit                                       │
└────────────────────────────────────────────┘
```

Notes:

- Room label carries state (● on / ○ off) and, in the All Rooms list,
  approximate brightness.
- Preset ticks are *nearest-match*: brightness buckets, temp presets by
  nearest mirek, colours by nearest xy distance (see §7).
- When disconnected: header/status item reads "Reconnecting…", room
  items are disabled, last-known state shown dimmed.
- First run (unpaired): menu is reduced to "Set up Wisp…" (opens wizard),
  no rooms.

### 4.2 Presets (hardcoded)

- **Brightness:** 10 / 25 / 50 / 75 / 100 %.
- **Colour temperature:** 2200K (Warm), 2700K (Soft), 4000K (Neutral),
  5500K (Daylight), 6500K (Cool) — converted to mirek for the API and
  clamped to the room's/light's `mirek_schema`.
- **Colour:** Warm White, Amber, Yellow, Green, Teal, Blue, Purple,
  Pink, Red — defined as xy values (or sRGB converted with gamut clamp).

### 4.3 Window

```
┌──────────────────┬───────────────────────────────────┐
│ Rooms            │ Living Room              [toggle] │
│  ★ Kitchen       │ Brightness  ─────●──────  75%     │
│ ● Living Room ◀  │ Temp        ────●──────── 2700K   │
│ ○ Bedroom        │ Colour      [swatches][picker]    │
│                  │ Lights                            │
│ ⚙ Preferences    │  Ceiling bulb        [toggle]     │
│                  │    brightness/temp/colour …       │
│                  │  Lamp                  [toggle]   │
└──────────────────┴───────────────────────────────────┘
```

- Left rail: rooms (alphabetical, ★ favourite, ●/○ state), Preferences.
- Main pane: selected room controls; **every light row expands to full
  per-light controls** (toggle, brightness, temp, colour) — this is the
  "full per-light control" decision. Controls render only for supported
  capabilities of that target.
- Temp slider displays Kelvin, sends mirek (`mirek = 1e6 / K`), range
  from the target's `mirek_schema`.
- Colour picker: swatch grid (the tray presets) + a native colour input;
  conversion per §7.
- Preferences pane: Bridge (name/IP/model, Re-pair, Forget), Default
  room (dropdown), Favourites (checkbox per room), Startup on login
  (toggle reflecting actual OS registration state), About (version).
- Close (X) hides to tray; Esc/Ctrl+Q semantics: Ctrl+Q quits.

### 4.4 First-run wizard (in window)

1. **Discover** — mDNS scan for `_hue._tcp` bridges (a few seconds,
   live list: name, IP, Bridge ID/model). Neighbours' bridges may appear;
   user picks theirs. Fallbacks: "Enter IP manually".
2. **Pair** — instruction "Press the link button on your Bridge", 30s
   countdown, retries `POST /api` until success or timeout
   (error 101 = button not pressed yet → keep polling, don't fail).
3. **Done** — fetch rooms/lights, suggest default room (first
   alphabetical or the room with lights on), land in main window.

### 4.5 Icon

Simple glowing orb with a tapering tail, readable at 16px, rendered
programmatically (Go `image`/PNG) at several sizes:

| State | Rendering |
|---|---|
| On | Orb tinted with default-room average colour, brightness-scaled, soft glow |
| Off (all default-room lights off) | Pale grey, dim silhouette |
| Disconnected | Frame swap bright↔dim every ~1s (flicker) |
| Unpaired | Outline-only wisp |

Averaging rules:

- Only **on** lights contribute colour/temp. Temp-only lights are
  converted mirek→approximate RGB. On/off-only lights contribute
  neutral warm white.
- Colour averaged in xy, then converted to RGB, clamped to sRGB;
  brightness = mean `dimming.brightness` of contributing lights
  (on/off-only lights count as 100).
- Regenerate only when the computed colour/brightness bucket changes
  (avoid PNG churn on every SSE event).

macOS caveat: template icons are monochrome masks and cannot show
colour — use a regular (non-template) icon on macOS, accepting normal
menu-bar appearance, and verify legibility early (see Risks).

## 5. Architecture

```
main.go  (Wails v3 app, systray, window lifecycle)
│
├── internal/hue/        CLIP v2 client (hand-rolled, no SDK)
│   ├── client.go        REST: GET room/light/bridge, PUT grouped_light/light
│   ├── discovery.go     mDNS (_hue._tcp) + manual IP
│   ├── pairing.go       POST /api link-button flow, cert fingerprint (TOFU)
│   ├── events.go        SSE GET /eventstream/clip/v2, reconnect/backoff
│   ├── types.go         Room, Light, capabilities, mirek/xy payloads
│   └── colour.go        RGB↔xy, Kelvin↔mirek, gamut clamp, averaging
├── internal/store/
│   ├── config.go        prefs JSON in os.UserConfigDir()/wisp/
│   ├── keychain.go      application key (go-keyring; file fallback)
│   └── autostart_*.go   per-OS login registration
├── internal/app/
│   ├── service.go       Wails-bound methods for the frontend
│   ├── state.go         in-memory rooms/lights model, mutex, subscribers
│   └── controller.go    sync engine: initial fetch, SSE merge, 30s poll
├── internal/tray/
│   ├── tray.go          Wails v3 SystemTray setup, menu rebuild (debounced)
│   ├── menu.go          pure menu-model builder (testable without GUI)
│   └── icon.go          orb renderer + flicker ticker
└── frontend/            Vite + TS (Svelte if scaffolding offers it)
    └── src/             wizard, room pane, light rows, preferences
```

Key points:

- **No external systray library.** Wails v3's built-in `SystemTray`
  shares the app's main loop, sidestepping the classic v2 + systray-lib
  loop conflicts. Linux uses StatusNotifierItem (KDE native). This
  resolves the original design's open question.
- **Single state model.** `app.State` is the source of truth; tray menu,
  icon, and frontend all render from it. SSE events merge partial
  updates into it; the 30s poll reconciles drift. Tray menu rebuilds
  are debounced (~150ms) to absorb event bursts.
- **Write pacing.** Slider drags and preset clicks coalesce/throttle
  writes (e.g. ≥100ms apart, last-value-wins per target) so we never
  hammer the Bridge; Hue applies its own fade.
- Tray click handlers stay fast: they enqueue a control intent, the
  controller performs the HTTP call off the UI thread.

## 6. Hue CLIP v2 specifics

- Base: `https://{bridgeIP}/clip/v2`, header `hue-application-key: {key}`.
  Bridge cert is self-signed: capture its SHA-256 fingerprint at pair
  time (TOFU) and verify on later connections; if pinning proves
  painful on a platform, MVP fallback is skip-verify scoped to the
  paired Bridge IP only (recorded as a risk, §9).
- Pairing: after discovery, user presses the Bridge link button, then
  poll `POST https://{ip}/api` `{"devicetype":"wisp#desktop",
  "generateclientkey":false}` until `success.username` (error 101 =
  not pressed). Store `username` as the application key. Do not request
  a client key (entertainment is out of scope).
- Read: `GET /resource/room`, `GET /resource/light`,
  `GET /resource/bridge` (identity/health). Room → its
  `services[].rid` of type `grouped_light` is the room control target.
- Control room: `PUT /resource/grouped_light/{rid}` with any of
  `{"on":{"on":bool}}`, `{"dimming":{"brightness":0..100}}`,
  `{"color_temperature":{"mirek":N}}`,
  `{"color":{"xy":{"x":..,"y":..},"gamut_type":"C"}}`.
- Control light: same payloads to `PUT /resource/light/{rid}`.
- Events: `GET /eventstream/clip/v2` (SSE, same auth header). Batches of
  `{type, data[]}`; merge `update` payloads for `room`/`light`/
  `grouped_light` into state. Reconnect with backoff 1→30s; full
  re-fetch after reconnect (the stream keeps only a short buffer).
- Errors: 401 → credential invalid → surface "Re-pair needed" in menu/
  prefs (not a modal). Network errors → disconnected state (§4.1).

## 7. Colour pipeline

- **Picker → Bridge:** sRGB → linear → XYZ → xy; clamp into the target's
  gamut (`gamut_type` A/B/C polygons) per light/room capability.
- **Bridge → icon/presets:** xy → XYZ → sRGB (gamut-clamped for display);
  mirek → Kelvin → approximate RGB for temp-only lights.
- **Preset tick-matching:** colour presets stored as xy; current room
  colour (xy) ticked by nearest xy distance. Temp ticked by nearest
  mirek. Brightness ticked by nearest bucket.
- All conversions unit-tested with known vectors (§10).

## 8. Persistence & OS integration

Config (`os.UserConfigDir()/wisp/config.json`, non-secret only):
`bridgeId`, `bridgeHost`, `certFingerprint`, `defaultRoomId`,
`favouriteRoomIds[]`. Application key lives in the OS keychain
(service `wisp`, account = bridgeId) via `go-keyring`; if no keychain
is available (headless Linux), fall back to a `0600` file and log a
warning. KDE's Secret Service provider must be verified early (§9).

Startup-on-login (opt-in, no admin):

- Windows: `HKCU\...\Run` value.
- macOS: LaunchAgent plist in `~/Library/LaunchAgents` (+ `launchctl`).
- Linux: `~/.config/autostart/wisp.desktop`.

Single instance: first launch takes an exclusive loopback listener
(fixed port, e.g. `127.0.0.1:47821`) and/or lockfile; a second launch
signals the first (`GET /show`) and exits.

Lifecycle (Wails v3):

- `ApplicationShouldTerminateAfterLastWindowClosed: false` (macOS).
- Window `WindowClosing` hook → `Hide()` + cancel (hide-on-close).
- Tray icon destroyed in `OnShutdown`; `Destroy()` on quit.

## 9. Risks & spikes (resolve in Phase 0/1)

1. **Wails v3 systray on KDE/Linux:** verify click opens menu, icon
   updates are prompt, and rebuilds don't flicker. KDE is the reference
   platform; GNOME without an AppIndicator-style shell extension may
   show no tray at all — degrade to window-only mode (accepted).
2. **KDE Secret Service + go-keyring:** verify on the reference machine;
   if KWallet doesn't expose a Secret Service, fallback file store
   becomes the Linux story (document it).
3. **mDNS discovery in Go:** pick a maintained lib (e.g.
   `grandcat/zeroconf`); discovery can fail on segmented/AP-isolated
   networks — manual-IP fallback in the wizard covers this.
4. **macOS coloured menu-bar icon:** template vs regular icon legibility
   needs an eyeball test; may end up monochrome-on-macOS.
5. **TLS to self-signed Bridge cert:** TOFU pinning implementation;
   fallback skip-verify has LAN MITM exposure — only acceptable because
   pairing happens on the user's own LAN, and only as fallback.
6. **Build prerequisites:** Wails v3 needs Go ≥1.26; Linux needs
   GTK4/WebKitGTK 6.0 dev packages (`wails3 doctor`); Windows needs
   WebView2 (preinstalled on Win10/11). Confirm `wails3 doctor` is
   clean on the reference machine before Phase 1.

## 10. Testing strategy

- **Unit:** colour conversions/gamut/averaging; mirek↔Kelvin; menu-model
  builder (pure function state→menu items); config/keychain fallback;
  event-merge logic.
- **Fake Bridge:** `httptest` TLS server implementing the CLIP v2
  endpoints + SSE used by the client; pairing flow against it
  (including error 101 → success sequence).
- **Manual checklist per release:** KDE (reference) — pair, toggle,
  presets, slider drag, disconnect Bridge (icon flicker + menu state),
  reconnect, hide-on-close, relaunch-focuses, startup toggle, quit.
  Smoke: Windows + macOS builds launch, tray renders, menu opens.

> **Status (2026‑12‑09):** Phases 0–6 implemented and running against a
> real BSB002 Bridge on KDE/Linux — tray‑click behaviour changed to
> “click toggles window anchored at tray” after hands‑on testing, and
> room→light resolution goes via devices (CLIP v2 children are devices).
> Keychain storage verified on KDE (no file fallback needed). Windows
> and macOS autostart code compiles (`GOOS=windows/darwin go build`);
> full GUI smoke on those OSes still outstanding. Installer/signing
> stretch remains.

## 11. Implementation phases

Each phase ends runnable; do not start the next with a broken previous.

**Phase 0 — Scaffold & tray spike** *(exit: tray icon + menu on KDE)*
`wails3 init`, Go 1.26 toolchain check (`wails3 doctor`), static orb
icon in Wails v3 systray, sample menu (Open/Quit), hide-on-close hook,
`ApplicationShouldTerminateAfterLastWindowClosed: false`. Validate
risk #1/#6.

**Phase 1 — Hue read path** *(exit: rooms/lights listed in window)*
Hand-rolled CLIP v2 client with a temporarily hardcoded Bridge IP +
key (env/flags): fetch rooms/lights/bridge, print + render in window.
Fake-Bridge tests for parsing.

**Phase 2 — Pairing & storage** *(exit: paired from wizard, survives restart)*
mDNS discovery, link-button pairing (101 polling), config file,
keychain (+fallback), wizard UI, manual-IP fallback, cert fingerprint
capture. Validate risks #2/#3/#5.

**Phase 3 — Tray MVP** *(exit: full tray control, no window needed)*
Menu builder (favourites-first, room submenus, presets, default room,
All on/off, Open/Quit), capability-aware submenu visibility, icon
renderer + averaging, disconnected/flicker state, menu debounce.

**Phase 4 — Window full control** *(exit: window parity + per-light)*
Room pane controls, per-light rows with full controls, colour picker
with gamut clamping, temp slider in Kelvin, write pacing/coalescing.

**Phase 5 — Live sync** *(exit: phone changes reflect ~instantly)*
SSE stream + merge, reconnect/backoff, 30s poll reconcile,
401→"Re-pair needed" surfacing, flicker ticker driving.

**Phase 6 — OS integration & polish** *(exit: daily-drivable)*
Autostart toggle (3 OSes), single-instance, preferences pane complete,
About/version, console logging tidy-up, KDE checklist pass,
Windows/macOS smoke builds. *Stretch, post-MVP:* file logging +
Copy-diagnostics, installers/signing, updater.

## 12. Residual open questions (non-blocking)

- Exact final colour-preset xy values/names (tune after seeing them on
  real bulbs).
- Single-instance IPC mechanism (loopback port vs lockfile+signal) —
  decided by whichever Phase 0 proves simplest cross-platform.
- Whether room submenus should also list per-light toggles later
  (deferred; window covers it in MVP).
