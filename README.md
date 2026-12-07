# lazycontainer

A terminal UI to manage Apple Containers without stress. Written in Go with [Bubbletea](https://github.com/charmbracelet/bubbletea) 🧋

![lazycontainerdemo](https://github.com/user-attachments/assets/71220800-46e3-4932-a0c0-9e4fe55ff99b)

## Requirements

- [Apple containers](https://github.com/apple/container) CLI **0.1.0**

```sh
$ brew install container
```

## Install

### Homebrew

```sh
$ brew install lazycontainer
```

## Usage

Start the terminal UI:

```
$ lazycontainer
```

Press `key-up` ⬆️ / `key-down` ⬇️ to navigate across containers.

Containers started with docker compose are grouped by project, like a desktop app: a header per project (`▾ deploy  3/3 up`) and, below it, each service by name. Containers that were not started by compose go under `standalone`. The Info tab also shows the project and service.

Press `tab` / `shift+tab` to move between the three panels (containers, images, details), or click a panel with the mouse. The focused panel is drawn with a thick blue border.

Press `left` / `right` to switch the container tabs: Info, Logs (live: new lines appear as the container writes them, and they follow the end unless you scroll up) and Stats (live CPU, memory, network, disk and process count, refreshed continuously; if the container restarts it keeps the last sample and recovers by itself).

In the Logs tab long lines wrap onto the next rows. Drag with the left mouse button over the logs to select text: it is highlighted and copied to the clipboard when you release the button (`pbcopy` on macOS, an OSC 52 escape elsewhere), and the tab bar shows `Copied N lines`. Wrapped rows are copied as one line. Dragging above or below the logs scrolls them. A click without dragging, `esc` (details panel focused), a resize or a reopened stream clears the selection.

Press `enter` to select a resource (container or image) and see its details. On a container, `enter` also moves the focus to the details panel.

Press `?` to open a modal with all keyboard shortcuts (`esc` or `?` closes it).

On a selected container: `u` start, `s` stop, `r` restart. The list shows the change at once (`starting`, `stopping`, `restarting`) and then the real state. It also refreshes every second, so changes made from another terminal show up by themselves.

Press `q` or `ctrl+c` to exit

## Features

This is an alpha release, so you may find bugs and missing features. Currently, these are the supported features:

- viewing the state of containers
- inspecting the details of a container
- vieweing the state of images
- inspecting the details of an image

## Running

1. **Clone the repository:**

   ```bash
   git clone https://github.com/andreybleme/lazycontainer
   cd lazycontainer
   ```

2. **Install dependencies:**

   Run the following command to install the necessary dependencies:

   ```bash
   go mod tidy
   ```

3. **Run the application:**

   You can run the application using the following command:

   ```bash
   go run cmd/main.go
   ```

## Contributing

Contributions are welcome! Feel free to submit a pull request or open an issue for any suggestions or improvements.

## License

This project is licensed under the MIT License. See the LICENSE file for more details.
