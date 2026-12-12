# AGENTS.md — Wisp

Wisp is a cross-platform tray app for Philips Hue lights (Go + Wails v3).
Tray/window interaction rules are documented in `traymenu.go`/`main.go`
comments and the Verify checklist below — read them before changing
behaviour.

## Release automation (canonical)

Wisp follows the Loopthread shared release contract. **Normative rules:**
the private `loopthread/agents` repo → `docs/release-contract.md`.
If this file and the contract disagree, the contract wins — unless an
explicit exception is documented below. Never invent a per-project release
scheme; fix shared logic in `loopthread/workflows` by branch + PR.

| Thing | Where |
|---|---|
| Contract (normative) | private agents repo → `docs/release-contract.md` |
| Stable publish (`vX.Y.Z` → immutable release) | `.github/workflows/release.yml` → shared `publish.yml` (`channel: stable`) |
| Unstable publish (moving `unstable` tag) | `.github/workflows/unstable.yml` → shared `publish.yml` (`channel: unstable`) |
| Version bumps / changelog / tags | `.github/workflows/release-please.yml` → shared wrapper |
| PR title Conventional Commits check | `.github/workflows/pr-title.yml` → shared wrapper |
| Per-OS build + packaging | `.github/actions/build-wisp` (local composite) |

Non-negotiables (short form; contract wins):

- Stable tags `vX.Y.Z` are immutable once published. Never reuse/delete.
- Unstable is exactly one moving prerelease, tag `unstable`, stamped
  `v<base>-unstable.<YYYYMMDD>.<short-sha>`, never `latest`.
- Every release ships `manifest.json` from the shared `publish.yml`.
  Updaters must read the manifest only — never parse tags/titles.
- Assets: `wisp-<version>-<target>.tar.gz` (`linux-x86_64`,
  `windows-amd64`, `macos-arm64`), uploaded as `release-<target>`
  artifacts.
- The tag must match every version manifest (below). Release automation
  validates this before building.
- Every commit and PR title follows Conventional Commits. Never hand-bump
  versions, edit `CHANGELOG.md`, or push release tags — merge the
  release-please PR instead.

### Version manifests (all synced by release-please)

| Manifest | Field |
|---|---|
| `main.go` | `var appVersion` (`// x-release-please-version`) |
| `build/config.yml` | `info.version` |
| `frontend/package.json` | `version` |
| `.release-please-manifest.json` | `"."` |

Configured by `release-please-config.json` (annotation and JSONPath
extra-files, plus `initial-version: 0.1.0`). Shipped manifests baseline
at `0.1.0`. The release-please manifest records the last released
version and is `0.0.0` before the first release; `initial-version`
pins that first release to `0.1.0` instead of release-please’s default
`1.0.0`.

### Documented exceptions to the contract

1. **No Docker, no mobile.** Desktop only: Linux, Windows, and macOS
   (`§2` Docker and `§7` mobile version codes are N/A; the Android/iOS
   Wails scaffolding has been removed).

## Working in this repo

Prereqs: Go per `go.mod` (≥1.26), Node ≥24 with pnpm (pinned via
`packageManager` in `frontend/package.json`; Taskfile defaults to pnpm),
Linux also needs GTK4 + WebKitGTK 6.0 dev packages. `wails3 doctor`
verifies the lot.

- Build: `wails3 build` → `bin/wisp`
- Test: `go test ./...`
- Dev: `wails3 dev`
- After changing Go services (`WispService` methods/DTOs): run
  `wails3 generate bindings` and commit the regenerated
  `frontend/bindings/` — the frontend will not typecheck without them.
- After changing `build/config.yml` `info:`: run
  `wails3 task common:update:build-assets` and commit the result.

Layout: `main.go` (app/window/tray bootstrap, single-instance),
`controller.go` (hub: state + SSE/poll sync + control),
`traymenu.go` (tray menu builder), `wispservice.go` (frontend bindings),
`singleinstance.go`; `internal/hue` (CLIP v2 client, discovery, pairing,
events, colour math, presets), `internal/store` (config + keychain),
`internal/autostart` (login items), `internal/update` (manifest-based
self-updater), `internal/tray` (orb icon renderer).

## Verify before claiming done

- [ ] `go test ./...` passes; bindings regenerated if services changed.
- [ ] Version manifests agree with each other (and with any tag).
- [ ] Stable: SemVer tag, no prerelease id, publish refuses overwrites.
- [ ] Unstable: tag `unstable`, title = stamped version, not latest.
- [ ] `manifest.json` attached by the shared publisher; assets named
      `wisp-<version>-<target>.tar.gz` with sha256 + size in the manifest.
- [ ] KDE/Linux manual smoke: window controls, tray menu (right-click),
      hide-on-close, quit from tray, disconnect/reconnect flicker.
