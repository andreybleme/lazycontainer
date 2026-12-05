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
- Keys: `tab` switches containers/images, `enter` loads details, `left/right` switches Info/Logs tab, `q`/`ctrl+c` quits. Update `README.md` when keys change.

## Code rules

- Shell out to the `container` CLI only from `pkg/`; the UI layer calls those packages.
- Handle empty lists and no selection (index bounds) before reading rows; see `loadContainerTab` and `loadImageInfo`.
- Add a test for each behavior change in `cmd/main_test.go`; pkg code that runs the CLI should keep parsing in testable functions.
- Code, comments and commit messages in English; Conventional Commits.
