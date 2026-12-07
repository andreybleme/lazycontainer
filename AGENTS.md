# AGENTS.md

lazycontainer is a terminal UI (Go, Bubbletea) that lists and inspects Apple `container` CLI containers and images.

## Commands

- Run: `go run ./cmd`
- Test: `go test ./...`
- Format/vet: `gofmt -l .` and `go vet ./...`
- Runtime requirement: the Apple `container` CLI (0.1.0) on `PATH`. Tests must not depend on it.

## Layout

- `cmd/main.go`: Bubbletea model, `Update`, `View`, layout (`resize`), program setup.
- `pkg/container/container.go`: wraps `container ls/inspect/logs`, parses JSON into `Container`/`ContainerDetails`.
- `pkg/image/image.go`: same for images.
- `pkg/util/utils.go`: placeholder.

## UI conventions

- The program runs in the alt screen and fills the whole terminal. `tea.WindowSizeMsg` calls `model.resize`, which sizes the tables, the logs viewport and, via `View`, the info box. Do not reintroduce fixed widths or heights for panes; derive them from `m.width`/`m.height`.
- Layout: left column (1/3 width, min 30) with containers on top and images below; the right pane is the info/logs box using the remaining width and full height.
- Borders cost 2 columns/rows, table cells add 2 columns of padding each. Keep `TestViewFillsTerminal` passing when changing layout (output must equal terminal width and height).
- Three panes (`pane` type): containers, images, details. `model.focus` receives keys; `model.source` is the table whose selection the details pane shows. Focus changes go through `focusPane`; the mouse is enabled (`tea.WithMouseCellMotion`) and clicks use `paneAt`. The focused pane has a thick blue border (`paneStyle`).
- Containers list: `container list --all --format json` is parsed by `container.ParseList`. Compose containers are detected by the labels `com.docker.compose.project` / `.service` and shown by service name under a project header (`buildRows`). `model.rows` maps each table row to a header or to `model.containers[idx]`; never index `m.containers` with the table cursor, use `selectedContainer()`. The cursor skips headers (`skipHeaders`) and `setContainers` keeps the selection by container ID.
- Live list: `Init` starts a loop (`listTick` -> `fetchListCmd` -> `listMsg` -> `listTick`); the next tick is scheduled when the answer arrives, never with a fixed ticker. `listGen` makes ticks and answers of a replaced loop harmless: bump it whenever something needs a fresh list (an action ended). Actions show a transient state (`pending`: starting/stopping/restarting) that wins over polled data; when the action ends the ID moves to `settling` and the transient state stays until the first fresh list, so the row never flashes the old state. `setContainers` skips the redraw when nothing visible changed.
- Live logs: `container logs --follow -n 1000` via `container.FollowLogs` (injected as `model.follow` so tests use a fake). `Update` wraps `update` and calls `syncLogs`, which opens/closes the stream so it always matches the screen (logs tab visible + selected container); do not open or close streams from handlers. A restart is detected by `Container.StartedAt` changing: the CLI starts a fresh log then, so the panel is cleared. Lines are grouped for `logBatchWindow` before one redraw. `logGen` drops chunks of replaced streams. Auto-follow only when the viewport is at the bottom. Always call `stopLogs` on quit so no `logs --follow` process is left behind.
- Logs wrapping and selection: `renderLogs` hard-wraps each raw line to `logsViewport.Width` (`wrapRows`, cached per line in `logWrap`, rebuilt when the width changes) and feeds the viewport with the flattened rows (`logRows`, `logStarts`); scroll math (`AtBottom`, `YOffset`, scrollbar) therefore counts wrapped rows, and `logTop`/`restoreTop` keep the same text on screen across trims and resizes. Mouse selection is in-app (the mouse is captured): `logsMouse` handles press/motion/release on the logs text (`logOrigin` is the screen cell of the first text cell), positions are `logPos{line, sub, col}` so they follow the text while lines arrive or the wheel scrolls. Dragging above/below the area scrolls one row per motion event. Release copies `selectionText` (no ANSI, rows of one wrapped line joined without newline) through the injected `model.copy` run as a `tea.Cmd` (`defaultCopy`: `pbcopy` on macOS, else OSC 52); the result arrives as `logCopiedMsg` and shows in the tab bar. The selection is cleared on resize, stream reopen, trimming under it, click and `esc`. Highlight is reverse video drawn in `logsView`, never in `View` side effects.
- Stats tab: `container stats --no-stream --format json` polled in a loop: the next sample is scheduled when the previous answer arrives (a sample takes ~2s, so never use a fixed ticker). `statsGen` invalidates old loops/answers; call `startStats` whenever the stats target changes. A stopped or restarting container makes the CLI answer `[]` (`ErrNotRunning`): keep polling and keep the last sample on screen. The tab bar is always rendered, whichever pane has the focus.
- Keys: `tab`/`shift+tab` cycle panes, `enter` loads details, `left/right` cycles Info/Logs/Stats tabs, `q`/`ctrl+c` quits. Add every new key to the `shortcuts` list in `cmd/main.go` (the `?` help modal is generated from it) and update `README.md`.

## Code rules

- Always run `gofmt -l .`, `go vet ./...` and `go test ./...` after every change, before reporting it as done. Report the result.
- Run the app with `go run cmd/main.go` (all code of the cmd package lives in main.go; keep it that way or use `go run ./cmd`) or with `air` for live reload.
- Shell out to the `container` CLI only from `pkg/`; the UI layer calls those packages.
- Handle empty lists and no selection (index bounds) before reading rows; see `loadContainerTab` and `loadImageInfo`.
- Add a test for each behavior change in `cmd/main_test.go`; pkg code that runs the CLI should keep parsing in testable functions.
- Code, comments and commit messages in English; Conventional Commits.
