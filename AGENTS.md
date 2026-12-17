# AGENTS.md — Wisp

Wisp is a cross-platform tray app for Philips Hue lights (Go + Wails v3,
Vue 3 frontend in `frontend/`).

## Architecture traps (read the comments in `main.go`/`controller.go` first)

- **`Hub` (`controller.go`) is the single source of truth.** The tray menu,
  tray icon, and frontend (`WispService.GetState`) all render from it. It is
  fed by an initial fetch, the CLIP v2 SSE stream, and a 30s reconciliation
  poll; SSE events arriving during a refresh are queued and replayed onto the
  new snapshot. Route state/control through `Hub` methods (writes are
  serialized by `controlMu`, applied optimistically, then a coalesced refresh
  is scheduled) — do not keep parallel state in `traymenu.go` or the frontend,
  and do not call `hue.Client` directly from UI layers. Tray menu/icon rebuilds
  come from the debounced (~150ms) `OnChange` callback only.
- **Room master state is not the Bridge's `grouped_light`.** The grouped
  brightness is an average of the on-lights, so `RoomMaster`
  (`syncRoomMasterLocked`) only adopts member values when *all* lights agree;
  otherwise only room commands update it. Don't "simplify" this back to using
  the grouped_light verbatim.
- **Certificate pinning fails closed.** The Bridge fingerprint is captured
  (TOFU) at pairing, stored in `config.json`, and checked in
  `VerifyConnection` on every REST/SSE connection (`internal/hue/client.go`).
  The `InsecureSkipVerify: true` there replaces CA verification *only* because
  the pin check does — never remove it, fall back to system trust, or send the
  Bridge key to an unpinned endpoint. Missing/changed pin ⇒ error, pair again.
- **An unreadable keychain at login is not "unpaired".**
  `store.ErrKeyUnavailable` keeps the saved pairing: `waitForKey` retries with
  backoff (2s doubling, capped at 32s: 2, 4, 8, 16, 32, … — distinct from the
  SSE reconnect backoff in `controller.go`, which caps at 30s) until the key
  appears, and a generation/wait token cancels stale waits. Don't turn this
  into a re-pair prompt.
- **Tray/window behaviour is deliberate.** Close hides the window to the tray
  (`WindowClosing` hook cancels + hides; quit lives in the tray menu only);
  tray click toggles the window anchored at the tray (`AttachWindow`), right-
  click opens the menu. Do **not** `defer tray.Destroy()` — Wails destroys it
  on shutdown and a second destroy panics (v3.1.0; see `main.go`). macOS uses
  accessory activation and must not terminate when the last window closes.
- **`WispService.GetState` must stay I/O-free** (coherent `Hub.Snapshot()`
  copy; no network or keychain I/O). The frontend polls it every 5s and
  suppresses polling while a command is in flight (`frontend/src/App.vue`) —
  keep that pairing, or stale polls will overwrite fresh state.
- **Assets:** without the `production` tag, `assets_dev.go` serves
  `frontend/dist` from disk, so `go test`/`go build` compile with no frontend
  build. With `production` (`wails3 build`), `assets_prod.go` embeds
  `frontend/dist` — build the frontend first if you invoke that tag manually.

## Working in this repo

- Prereqs: Go per `go.mod` (≥1.26), Node ≥24 with pnpm (pinned via
  `packageManager` in `frontend/package.json`; root `Taskfile.yml` defaults to
  pnpm), Linux also needs GTK4 + WebKitGTK 6.0 dev packages. `wails3 doctor`
  verifies the lot.

  ```sh
  go test ./...                                  # backend tests
  go test ./internal/hue -run TestRGBToXYKnownVectors  # one focused test
  wails3 generate bindings -ts -i                # after changing WispService methods/DTOs
  wails3 build                                   # frontend (pnpm) + Go binary -> bin/
  wails3 dev                                     # Vite on port 9245 (WAILS_VITE_PORT, strictPort)
  ```

- After changing Go services, run `wails3 generate bindings -ts -i`, commit
  the regenerated `frontend/bindings/`, and only then `pnpm build` — CI
  (`build-wisp`) regenerates and fails on `git diff` in that directory, and
  the frontend won't typecheck without them. There is no frontend lint/test
  script; typechecking is `vue-tsc`, run as part of `pnpm build` in
  `frontend/`.
- After changing `build/config.yml` `info:`/`fileAssociations:`, run
  `wails3 task common:update:build-assets` and commit the result.
- **There is no `ci.yml`.** PRs get only the pr-title check; `go test ./...`
  runs inside the release/unstable builds (`.github/actions/build-wisp`).
  Run tests + bindings regeneration yourself before pushing.
- Live tests are opt-in and skipped by default: `WISP_LIVE_DISCOVER=1`
  (`TestDiscoverLive`, real LAN) and `WISP_LIVE_UPDATE=1` (real GitHub
  releases). A green default run does not cover them.
- Dev overrides without pairing/keychain: `WISP_HUE_KEY` (with
  `WISP_BRIDGE_HOST` / `WISP_HUE_CERT_FINGERPRINT`) in `bridgeTarget()`, and
  `WISP_WINDOW_WIDTH` / `WISP_WINDOW_HEIGHT` for the window size.
- Branch off `main` and PR into `main`; never commit/push to `main` directly
  (the only exception fleet-wide is `loopthread/agents`). Every commit and PR
  title follows Conventional Commits — a squash merge reuses the PR title as
  the commit, and release-please derives versions from it.

Non-obvious layout: `internal/store` (config JSON + OS keychain, with a 0600
credentials-file fallback; the Bridge key is never in `config.json`),
`internal/update` (manifest-only updater provider), and `internal/tray`
(`RenderMark` orb renderer — the tray *menu* builder is the root
`traymenu.go`). Single-instance (`singleinstance.go`) claims fixed
`127.0.0.1:47821`: a second launch asks the first to show its window, but a
busy port with no Wisp health response continues without the lock.
`icons/icon.svg` is the canonical icon and `build/appicon.svg` an identical
copy — keep them in sync; `build/appicon.png`/`appicon.icon` feed
`wails3 task common:generate:icons`, so regenerate rather than hand-editing
bitmaps. `scripts/package-linux.sh` turns the built Linux binary into the
stable §8 AppImage + `.tar.gz` pair.

## Release automation (canonical)

Wisp follows the Loopthread shared release contract. **Normative rules:**
the private `loopthread/agents` repo → `docs/release-contract.md` (and
`docs/workflows.md` before touching any `.github/workflows/*` file, and
`docs/known-violations.md` before "fixing" a convention gap — e.g. wisp's
missing `ci.yml` and timeout-less publish caller jobs are known, deliberate
gaps, not regressions to fix as a side effect). If this file and the contract
disagree, the contract wins. Never invent a per-project release scheme; fix
shared logic in `loopthread/workflows` by branch + PR (shared `@main` refs
are intentional).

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
  A maintainer pushes the tag after the release-please PR merges; agents
  never push release tags.
- Unstable is exactly one moving prerelease, tag `unstable`, stamped
  `v<base>-unstable.<YYYYMMDD>.<short-sha>`, never `latest`. It is gated on
  the shared `code-changed` action, so docs-only pushes (root `*.md`,
  `docs/**`) publish no new build.
- Every release ships `manifest.json` from the shared `publish.yml`.
  Updaters must read the manifest only — never parse tags/titles — select
  assets by exact contract name, and verify sha256 + size before installing.
- Stable desktop assets are exactly the release-contract §8 matrix, uploaded
  as `release-<target>` artifacts:
  `wisp-<version>-windows-amd64.exe` (NSIS installer),
  `wisp-<version>-macos-arm64.dmg`,
  `wisp-<version>-linux-x86_64.AppImage` + `.tar.gz`, and
  `wisp-<version>-linux-arm64.AppImage` + `.tar.gz`. Unstable stays as-is:
  raw `wisp-<version>-<target>.tar.gz` archives for `linux-x86_64`,
  `windows-amd64`, and `macos-arm64`. `build-wisp` takes a `channel` input;
  `scripts/package-linux.sh` builds the stable Linux pair.
- The updater selects exact contract asset names per channel and platform.
  Stable Linux prefers the AppImage when running from one and the `.tar.gz`
  otherwise; stable Windows/macOS stage and launch the `.exe`/`.dmg`
  installer; unstable keeps raw `.tar.gz` self-replacement.
- The tag must match every version manifest (below); the stable workflow's
  `validate` job refuses to build otherwise.
- Never hand-bump versions, edit `CHANGELOG.md`, or push release tags —
  merge the release-please PR instead. (Its CI-on-PR needs the
  `RELEASE_TOKEN` secret; without it the fallback `GITHUB_TOKEN` won't
  trigger downstream workflows — see `release-please.yml`.)

### Version manifests (all synced by release-please)

| Manifest | Field |
|---|---|
| `main.go` | `var appVersion` (`// x-release-please-version`) |
| `build/config.yml` | `info.version` (`# x-release-please-version`) |
| `frontend/package.json` | `version` |
| `.release-please-manifest.json` | `"."` |

Configured by `release-please-config.json` (annotation and JSONPath
extra-files). `.release-please-manifest.json` records the last released
version and is maintained by release-please; never hand-edit it. The
`build-wisp` action re-stamps all four from its `version` input on every
build — load-bearing for unstable; for stable, the `validate` job has
already required the tag to match all four.

### Documented exceptions to the contract

1. **No Docker or mobile builds.** Only desktop releases are published
   (contract `§2` Docker and `§7` mobile version codes are N/A; the
   server/docker Taskfile tasks are unused Wails scaffolding).

## Verify before claiming done

- [ ] `go test ./...` passes; bindings regenerated (`git diff --exit-code
      frontend/bindings` clean) if services changed; `pnpm build` in
      `frontend/` if frontend code changed.
- [ ] If release wiring changed: version manifests agree with the tag, stable
      is plain SemVer with no prerelease id and ships the §8 desktop matrix
      (Windows NSIS installer, macOS `.dmg`, Linux AppImage + `.tar.gz` for
      x86_64 and arm64), unstable is the single moving `unstable` tag (not
      `latest`) with raw `.tar.gz` archives, and `manifest.json`/asset naming
      hold.
- [ ] KDE/Linux manual smoke: tray
      icon/menu (right-click), click-to-toggle window, hide-on-close, quit
      from tray, disconnect flicker + reconnect convergence, and
      start-on-login before the keychain unlocks (pairing kept, no re-pair).
