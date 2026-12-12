<p align="center">
  <img src="icons/icon.svg" alt="Wisp icon" width="88" height="88" />
</p>

# Wisp

A small cross-platform system-tray app for controlling Philips Hue lights.
Its tray icon is a little glowing wisp whose colour/brightness reflects
the lights (default room).

**Status:** working against a real Bridge (discovery, link-button
pairing, keychain storage, certificate pinning), live state via CLIP v2
SSE + 30s poll, full tray menu (favourites, room preset submenus, all
on/off, dynamic wisp icon), and window controls (room + per-light
brightness/temp/colour), startup-on-login (all 3 OSes), single-instance,
and file logging. Remaining stretch: signed installers.

## Build & run

Prerequisites: Go 1.26+, Node via pnpm (`pnpm` on PATH), and on Linux
GTK4 + WebKitGTK 6.0 dev packages (`wails3 doctor` checks everything).

```sh
go test ./...              # backend tests
wails3 generate bindings   # after changing Go services
wails3 build               # frontend (pnpm) + Go binary -> bin/wisp
./bin/wisp
```

Dev mode: `wails3 dev` (the Taskfile defaults `PACKAGE_MANAGER=pnpm`).

## Releases

Wisp follows the Loopthread shared release contract (summarised in
[AGENTS.md](AGENTS.md)):

- **Stable:** release-please PR bumps version/changelog → merge →
  `vX.Y.Z` tag → shared publisher attaches immutable assets
  `wisp-<version>-<target>.tar.gz` plus `manifest.json`.
- **Unstable:** every push to `main` that changes code rebuilds the single moving
  `unstable` prerelease, stamped
  `v<base>-unstable.<YYYYMMDD>.<short-sha>` (never marked latest).

Conventional Commits drive versioning — never hand-bump versions or
push tags. The self-updater reads each channel's `manifest.json`, selects
the exact contract asset for the platform, and verifies its sha256 and size
before installing.

## Release smoke checklist

1. Wisp icon appears in the system tray (KDE: StatusNotifierItem).
2. Clicking the tray icon toggles the main window anchored at the tray;
   right-clicking opens the menu.
3. Pair a Bridge, then verify room and per-light controls in both the window
   and tray. External changes should appear through SSE without waiting for the
   30-second reconciliation poll.
4. Disconnect the Bridge: controls disable, the status changes, and the tray
   wisp flickers. Reconnect and verify state converges without a restart.
5. Close the window to hide it; “Open Wisp” restores it; “Quit Wisp” exits.
6. Check discovery with no Bridges present, then retry. Check a failed pairing
   attempt and confirm the error is visible.
7. Confirm “Forget bridge” requires confirmation and returns Wisp to setup.
8. Verify start-on-login, log-path display, keyboard focus, reduced motion, and
   the 480×420 minimum window size.

## Login startup

Wisp can start before the desktop keychain (KWallet, GNOME Keyring) is ready.
In that case it keeps the saved pairing and waits for the key instead of asking
you to pair again. The window and tray show the waiting state, and live control
starts as soon as the key is readable.

## Bridge trust

Hue Bridges use self-signed HTTPS certificates. Wisp captures the Bridge
certificate’s SHA-256 fingerprint during pairing, stores it with the local
configuration, and verifies it on every REST and SSE connection. If the
certificate changes, Wisp fails closed and asks you to pair again rather than
sending the Bridge application key to an unverified endpoint.

## License

Wisp is released under the [MIT License](LICENSE).
