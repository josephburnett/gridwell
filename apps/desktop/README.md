# gridwell-desktop

Electron shell for Gridwell. It hosts the Go backend as a loopback sidecar and
renders live URL tiles as native `WebContentsView` overlays floated over the
WASM canvas.

## Dev

Build the sidecar + wasm and install the desktop deps once (online):

```sh
cd ../.. && make vendor
```

Then create a home and run the app (offline from here on):

```sh
make launch                      # against ~/.gridwell
GRIDWELL_HOME=/path make launch  # against another node directory
```

`make launch` builds the sidecar + wasm, compiles the TS, and runs Electron
with Chromium's OS sandbox on. Live URL tiles load untrusted web content, and
the sandbox is what contains it; a modern Linux/WSL2 kernel with
unprivileged user namespaces needs no setuid helper. The app spawns
`<repo>/gridwell serve` with an ephemeral loopback port as `--bind-default`,
waits for the bound address, and loads the renderer from that origin. An
explicit `web.bind` in `~/.gridwell/server.yaml` overrides the default — that
is how one server serves both the desktop window and a phone. The node's one
database is `~/.gridwell/gridwell.db`.

Overrides (env): `GRIDWELL_SIDECAR` (binary path), `GRIDWELL_STATIC`
(web assets dir), `GRIDWELL_HOME` (config + DB root, default `~/.gridwell`).

## Test

```sh
npm run typecheck         # tsc --noEmit
npm test                  # pure-logic unit tests (lines, viewutil)
npm run test:integration  # xvfb: registry hosts a real WebContentsView + capture
npm run test:bridge       # xvfb: full preload->ipcMain->registry->freeze path
```

The end-to-end suites are the repo's `make check-e2e` and `make check-web`.
They run on several workers, each Electron worker on an Xvfb it starts
itself (`e2e/display.ts`), so they need `Xvfb` on `PATH` and no `xvfb-run`;
`GRIDWELL_E2E_WORKERS` sets the count. Specs tagged `@timing` run after the
rest, one at a time (`e2e/projects.ts`). To run only some specs:
`make check-e2e PW_FLAGS="shell-drop text-paste"`.

Launching the GUI needs a display (on a display-less box, `xvfb-run -a
electron .`). If a kernel ever lacks unprivileged user namespaces and Electron
refuses to start, `--no-sandbox` is the escape hatch — but it disables the
containment for untrusted URL-tile content, so prefer enabling user namespaces.

## How live URL tiles work

A frozen URL tile is a JPEG drawn into the canvas. Descending goes live: the
renderer calls `window.gridwell.placeWebview` and the main process floats a
native `WebContentsView` over the pane's content box, with the one shared
set of browser cookies and storage (the `persist:gridwell` partition). `syncURLViews` tracks the view to its
content box every draw and parks it off-screen during drag and menu gestures
so canvas overlays paint on top, capturing one preview first for the pane to
show meanwhile. A `MirrorPump` captures the live views another pane shows, on
a modest cadence, so those panes mirror navigation. On
ascend the view is captured once more, the capture and title are persisted
through `SetTile`, the address it settled on is written as content through
`WriteContent`, and the view is destroyed.

## Packaging (hermetic AppImage)

The build is split into one online bootstrap and any number of offline builds.

```sh
cd ../.. && make vendor   # ONE online step: pins + caches everything
cd ../.. && make dist     # offline: produces out/Gridwell-<ver>.AppImage
```

`make vendor` runs `npm ci` against the committed `package-lock.json` and
warms three repo-local caches under `apps/desktop/.cache/` (gitignored):

- `npm/` — the npm package store (`npm ci --offline` source).
- `electron/` — the Electron runtime zip (`electron_config_cache`).
- `electron-builder/` — electron-builder's helper binaries and the AppImage
  runtime (`ELECTRON_BUILDER_CACHE`).

After that, `make dist` needs no network. It produces a single self-contained
`Gridwell-<ver>.AppImage` bundling the Electron runtime, the **static** Go
sidecar (built `CGO_ENABLED=0`), and the wasm assets. The AppImage uses
electron-builder's static runtime, so it does **not** depend on FUSE and runs
on any glibc desktop:

```sh
./out/Gridwell-*.AppImage                       # run it
./out/Gridwell-*.AppImage --appimage-extract    # inspect the bundle
```

`extraResources` bundles the sidecar binary (`../../gridwell`) and the web
assets (`../../web`) under the app's `resources/` dir; `paths.ts` resolves them
from `process.resourcesPath` at runtime, falling back to the dev tree.

**Other platforms:** the linux target is AppImage; mac is dmg and win is nsis
(see `build` in `package.json`). The bundled sidecar is host-arch — to package
for another OS/arch, cross-compile it first and build on/for that platform:

```sh
cd ../gridwell && GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o ../../gridwell .
```
