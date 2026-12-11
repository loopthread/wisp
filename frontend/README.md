# Wisp frontend

Vue 3, TypeScript, and Vite UI for Wisp. The visual language is shared with the
tray renderer: charcoal glass, cool cyan light, and the tapering wisp mark.

## Requirements

- Node.js 24 or newer
- pnpm 12.26.0 (pinned by `packageManager`)
- Wails v3 CLI for native development and binding generation

## Commands

```sh
pnpm install --frozen-lockfile
pnpm dev          # Vite only; Wails service calls will fail outside the desktop runtime
pnpm build        # typecheck (vue-tsc) and production bundle
pnpm build:dev    # unminified development bundle
pnpm preview      # serve the built bundle
```

Use `wails3 dev` from the repository root for the real desktop runtime, tray, and
Bridge services. `pnpm dev` is useful for pure layout and styling work.

## Generated bindings

`bindings/` is generated from the Go `WispService` by Wails. Do not edit it by
hand. After changing service methods or DTOs:

```sh
wails3 generate bindings -ts -i
```

Commit the regenerated bindings together with the Go change. `wails3 build` also
regenerates them automatically.

## Structure

```text
index.html              Vite entry document
public/wisp.svg         Application favicon / wisp mark
src/main.ts             Vue bootstrap and global stylesheet import
src/App.vue             Setup, room rail, room controls, preferences
src/components/         WispMark and LightCard components
src/hue.ts              Kelvin/mirek, range, percentage, and colour helpers
src/style.css           Design tokens, reset, focus, and reduced-motion defaults
bindings/               Generated Wails TypeScript bindings (do not edit)
vite.config.ts          Vite + Vue + Wails runtime plugins
```

## Behaviour notes

- `App.vue` loads a coherent `GetState()` snapshot and polls it every five
  seconds while paired. The Hub itself stays current through CLIP v2 SSE.
- Controls are disabled while the Bridge is disconnected, while an action is in
  flight, or while a forget is pending.
- Setup errors, pairing progress, and connection changes are announced with
  status/alert roles. Discovery can always be retried.
- Temperatures use one kelvin range per room or light, clamped to the range the
  target hardware actually supports.
- The layout is responsive down to the supported 480×420 minimum; on narrow
  windows the rail stacks above the scrolling control pane.

## Theming

`src/style.css` defines the shared tokens (`--ink`, `--accent`, surfaces,
borders, radii). `App.vue` and the components use scoped styles for layout.
Keep the icon-driven cyan/charcoal identity, visible keyboard focus, and
`prefers-reduced-motion` support when changing the UI.

## Production embedding

The production Go build embeds `frontend/dist` through `assets_prod.go`. Tests
and development builds use `assets_dev.go`, so `go test ./...` does not require
a frontend bundle.

## Verification

```sh
pnpm build
cd .. && go test ./... && wails3 build
```

Manual checks worth repeating for UI changes: 480×420 and 1200×800 layouts,
offline state, discovery with no Bridges then retry, failed pairing, no rooms
with ungrouped lights, keyboard-only navigation, and reduced motion.
