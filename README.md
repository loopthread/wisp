# Wisp

A small cross-platform system-tray app for controlling Philips Hue lights.
Its tray icon is a little glowing wisp whose colour/brightness reflects
the lights (default room). See [DESIGN.md](DESIGN.md) for the full design
and implementation plan.

**Status: Phases 1–4 working** against a real Bridge (discovery,
link-button pairing, keychain storage), live state via CLIP v2 SSE +
30s poll, full tray menu (favourites, room preset submenus, all
on/off, dynamic wisp icon), and window controls (room + per-light
brightness/temp/colour), startup-on-login (all 3 OSes), single-instance,
and file logging (Phase 6). Remaining stretch: signed installers.

## Build & run

Prerequisites: Go 1.26+, Node via pnpm (`pnpm` on PATH), and on Linux
GTK4 + WebKitGTK 6.0 dev packages (`wails3 doctor` checks everything).

```sh
wails3 generate bindings   # after changing Go services
wails3 build               # frontend (pnpm) + Go binary -> bin/wisp
./bin/wisp
```

Dev mode: `wails3 dev` (the Taskfile defaults `PACKAGE_MANAGER=pnpm`).

## Releases

Wisp follows the Loopthread shared release contract
(`loopthread/.github/docs/release-contract.md`, summarised in
[AGENTS.md](AGENTS.md)):

- **Stable:** release-please PR bumps version/changelog → merge →
  `vX.Y.Z` tag → shared publisher attaches immutable assets
  `wisp-<version>-<target>.tar.gz` plus `manifest.json`.
- **Unstable:** every push to `main` rebuilds the single moving
  `unstable` prerelease, stamped
  `v<base>-unstable.<YYYYMMDD>.<short-sha>` (never marked latest).

Conventional Commits drive versioning — never hand-bump versions or
push tags. No self-updater yet (documented exception in AGENTS.md).

## POC checklist

1. Wisp icon appears in the system tray (KDE: StatusNotifierItem).
2. Clicking the tray icon toggles the main window anchored at the tray;
   right-clicking it opens the menu.
3. "Tray icon (spike)" swaps the icon colour; "Flicker test" swaps
   brightness — proving runtime icon re-rendering.
4. Closing the window hides it to the tray; "Open Wisp" brings it back.
5. "Quit Wisp" in the tray menu exits.
