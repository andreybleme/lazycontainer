package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	container "lazycontainer/pkg/container"
	image "lazycontainer/pkg/image"
)

// pane identifies one of the three panels.
type pane int

const (
	paneContainers pane = iota
	paneImages
	paneInfo
	paneCount
)

// paneStyle draws the focused panel with a thick, bright border so it stands
// out from the others (thin grey border).
func paneStyle(focused bool) lipgloss.Style {
	if focused {
		return lipgloss.NewStyle().
			BorderStyle(lipgloss.ThickBorder()).
			BorderForeground(lipgloss.Color("39"))
	}
	return lipgloss.NewStyle().
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240"))
}

type model struct {
	containersTable table.Model
	containers      []container.Container
	rows            []listRow // what each row of containersTable shows

	imageTable table.Model
	images     []image.Image

	infoBox string

	containerTab string
	logsViewport viewport.Model

	width  int
	height int

	showHelp bool

	// focus is the panel that receives keys. source is the table whose
	// selection the info panel shows (the info panel itself never changes it).
	focus  pane
	source pane

	stats    container.Stats
	statsID  string
	statsErr error
	hasStats bool // stats holds a good sample of statsID
	statsGen int
}

// statsInterval is the pause between the end of one stats sample and the start
// of the next. Each sample already takes ~2s in the CLI, so the next one is
// scheduled when the previous answer arrives: requests never pile up.
const statsInterval = time.Second

type statsTickMsg struct{ gen int }

type statsMsg struct {
	gen   int
	id    string
	stats container.Stats
	err   error
}

func statsTick(gen int) tea.Cmd {
	return tea.Tick(statsInterval, func(time.Time) tea.Msg { return statsTickMsg{gen} })
}

// statsActive reports whether the stats tab is currently visible.
func (m model) statsActive() bool {
	return m.source == paneContainers && m.containerTab == containerStatsTab
}

func (m model) fetchStatsCmd() tea.Cmd {
	c, ok := m.selectedContainer()
	if !ok {
		return nil
	}
	id, gen := c.ID, m.statsGen
	return func() tea.Msg {
		s, err := container.GetStats(id)
		return statsMsg{gen: gen, id: id, stats: s, err: err}
	}
}

// startStats takes a sample now. Bumping statsGen invalidates any loop (and
// in-flight answer) started earlier. The loop continues from statsMsg.
func (m *model) startStats() tea.Cmd {
	m.statsGen++
	return m.fetchStatsCmd()
}

// focusPane moves the keyboard focus. It does not change what the details
// panel shows (m.source): that only changes when a resource is opened.
func (m *model) focusPane(p pane) tea.Cmd {
	m.focus = p
	m.containersTable.Blur()
	m.imageTable.Blur()
	switch p {
	case paneContainers:
		m.containersTable.Focus()
	case paneImages:
		m.imageTable.Focus()
	}
	return nil
}

var containerTabs = []string{containerInfoTab, containerLogsTab, containerStatsTab}

// openContainerTab loads the current tab of the selected container.
func (m *model) openContainerTab() tea.Cmd {
	if m.containerTab == containerStatsTab {
		return m.startStats()
	}
	m.loadContainerTab()
	return nil
}

// cycleTab moves to the next (dir=1) or previous (dir=-1) container tab.
func (m *model) cycleTab(dir int) tea.Cmd {
	i := 0
	for j, t := range containerTabs {
		if t == m.containerTab {
			i = j
		}
	}
	m.containerTab = containerTabs[(i+dir+len(containerTabs))%len(containerTabs)]
	if m.containerTab == containerStatsTab {
		return m.startStats()
	}
	m.loadContainerTab()
	return nil
}

// layout returns the panel sizes derived from the terminal size.
func (m model) layout() (leftW, rightW, topH, bottomH int) {
	leftW = max(minLeftWidth, m.width/3)
	rightW = max(10, m.width-leftW)
	topH = m.height / 2
	bottomH = m.height - topH
	return
}

// paneAt returns the panel under a terminal cell.
func (m model) paneAt(x, y int) (pane, bool) {
	if m.width == 0 || m.height == 0 || x < 0 || y < 0 || x >= m.width || y >= m.height {
		return 0, false
	}
	leftW, _, topH, _ := m.layout()
	switch {
	case x >= leftW:
		return paneInfo, true
	case y < topH:
		return paneContainers, true
	default:
		return paneImages, true
	}
}

// actionDoneMsg reports the result of an async container action.
type actionDoneMsg struct {
	label string
	id    string
	err   error
}

func containerAction(label, id string, fn func(string) error) tea.Cmd {
	return func() tea.Msg {
		return actionDoneMsg{label: label, id: id, err: fn(id)}
	}
}

// listRow describes one row of the containers table: either a project header
// or a container (idx points into model.containers).
type listRow struct {
	header bool
	idx    int
}

const standaloneGroup = "standalone"

// buildRows groups containers by compose project, like a desktop app does:
// a header row per project followed by its services, then the containers that
// were not started by compose. Projects and services are sorted by name.
func buildRows(containers []container.Container) ([]listRow, []table.Row) {
	groups := map[string][]int{}
	var projects []string
	var standalone []int
	for i, c := range containers {
		if c.Project == "" {
			standalone = append(standalone, i)
			continue
		}
		if _, ok := groups[c.Project]; !ok {
			projects = append(projects, c.Project)
		}
		groups[c.Project] = append(groups[c.Project], i)
	}
	sort.Strings(projects)
	byName := func(idxs []int) {
		sort.SliceStable(idxs, func(a, b int) bool {
			ca, cb := containers[idxs[a]], containers[idxs[b]]
			if ca.Name != cb.Name {
				return ca.Name < cb.Name
			}
			return ca.ID < cb.ID
		})
	}

	var rows []listRow
	var tableRows []table.Row
	add := func(title string, idxs []int) {
		byName(idxs)
		running := 0
		for _, i := range idxs {
			if containers[i].State == "running" {
				running++
			}
		}
		rows = append(rows, listRow{header: true})
		tableRows = append(tableRows, table.Row{"▾ " + title, fmt.Sprintf("%d/%d up", running, len(idxs))})
		for _, i := range idxs {
			c := containers[i]
			dot := "○"
			if c.State == "running" {
				dot = "●"
			}
			rows = append(rows, listRow{idx: i})
			tableRows = append(tableRows, table.Row{"  " + dot + " " + c.Name, c.State})
		}
	}
	for _, p := range projects {
		add(p, groups[p])
	}
	if len(standalone) > 0 {
		add(standaloneGroup, standalone)
	}
	return rows, tableRows
}

func (m *model) selectedContainer() (container.Container, bool) {
	index := m.containersTable.Cursor()
	if index < 0 || index >= len(m.rows) || m.rows[index].header {
		return container.Container{}, false
	}
	return m.containers[m.rows[index].idx], true
}

// setContainers replaces the list and keeps the selection on the same
// container (by ID) when it still exists; otherwise it selects the first one.
func (m *model) setContainers(containers []container.Container) {
	prevID := ""
	if c, ok := m.selectedContainer(); ok {
		prevID = c.ID
	}
	m.containers = containers
	var tableRows []table.Row
	m.rows, tableRows = buildRows(containers)
	m.containersTable.SetRows(tableRows)

	cursor := 0
	for i, r := range m.rows {
		if r.header {
			continue
		}
		if containers[r.idx].ID == prevID {
			cursor = i
			break
		}
		if cursor == 0 {
			cursor = i // first container row as fallback
		}
	}
	m.containersTable.SetCursor(cursor)
}

// skipHeaders moves the cursor off a project header, in the direction the
// user was moving, so headers are never selected.
func (m *model) skipHeaders(before int) {
	cur := m.containersTable.Cursor()
	if cur < 0 || cur >= len(m.rows) || !m.rows[cur].header {
		return
	}
	dir := 1
	if cur < before {
		dir = -1
	}
	for _, d := range []int{dir, -dir} {
		for i := cur; i >= 0 && i < len(m.rows); i += d {
			if !m.rows[i].header {
				m.containersTable.SetCursor(i)
				return
			}
		}
	}
}

func (m *model) refreshContainers() {
	containers, err := container.ListAll()
	if err != nil {
		m.infoBox = fmt.Sprintf("Error listing containers: %v", err)
		return
	}
	m.setContainers(containers)
}

// container tab menu constants
const (
	containerInfoTab  = "Info"
	containerLogsTab  = "Logs"
	containerStatsTab = "Stats"
	infoBoxWidth      = 60
	infoBoxRows       = 10
	minLeftWidth      = 30
)

// resize fits every pane to the terminal size: the two tables are stacked in
// a left column and the info box takes the remaining width, full height.
func (m *model) resize(width, height int) {
	m.width, m.height = width, height

	leftWidth, rightWidth, topHeight, bottomHeight := m.layout()

	m.containersTable.SetColumns(tableColumns(m.containersTable.Columns(), leftWidth-2, leftWidth-2-13))
	m.imageTable.SetColumns(tableColumns(m.imageTable.Columns(), leftWidth-2, (leftWidth-2)*6/10))
	m.containersTable.SetHeight(max(3, topHeight-2))
	m.imageTable.SetHeight(max(3, bottomHeight-2))

	// info box: border (2) + horizontal padding (4); tabs row (1) + border (2)
	// 1 column is reserved for the scrollbar
	m.logsViewport.Width = max(1, rightWidth-7)
	wasAtBottom := m.logsViewport.AtBottom()
	m.logsViewport.Height = max(1, height-3)
	if wasAtBottom {
		m.logsViewport.GotoBottom()
	}
}

// tableColumns keeps titles and sizes the first column to firstWidth and the
// second to fill the inner width (each cell adds 2 columns of padding).
func tableColumns(cols []table.Column, inner, firstWidth int) []table.Column {
	if len(cols) < 2 {
		return cols
	}
	firstWidth = max(4, min(firstWidth, inner-8))
	cols[0].Width = firstWidth
	cols[1].Width = max(1, inner-firstWidth-4)
	return cols
}

func (m model) Init() tea.Cmd {
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case statsMsg:
		if msg.gen != m.statsGen {
			return m, nil // answer of a loop that was replaced
		}
		if msg.err == nil {
			m.stats, m.statsID, m.hasStats = msg.stats, msg.id, true
		} else if msg.id != m.statsID {
			m.hasStats = false // never show another container's numbers
			m.statsID = msg.id
		}
		m.statsErr = msg.err
		if !m.statsActive() {
			return m, nil
		}
		return m, statsTick(msg.gen)
	case statsTickMsg:
		if msg.gen != m.statsGen || !m.statsActive() {
			return m, nil
		}
		return m, m.fetchStatsCmd()
	case tea.MouseMsg:
		if m.showHelp {
			return m, nil
		}
		p, ok := m.paneAt(msg.X, msg.Y)
		if !ok {
			return m, nil
		}
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			return m, m.focusPane(p)
		}
		// wheel over the logs scrolls them, whatever panel has the focus
		if p == paneInfo && m.source == paneContainers && m.containerTab == containerLogsTab {
			m.logsViewport, cmd = m.logsViewport.Update(msg)
		}
		return m, cmd
	case actionDoneMsg:
		if msg.err != nil {
			m.infoBox = fmt.Sprintf("Failed to %s %s: %v", msg.label, msg.id, msg.err)
		} else {
			m.infoBox = fmt.Sprintf("Container %s: %s done", msg.id, msg.label)
		}
		m.refreshContainers()
		return m, nil
	case tea.KeyMsg:
		if m.showHelp {
			switch msg.String() {
			case keyHelp, "esc":
				m.showHelp = false
			case "q", "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}
		switch msg.String() {
		case keyHelp:
			m.showHelp = true
			return m, nil
		case keyStart, keyStop, keyRestart:
			if m.focus == paneImages {
				return m, nil
			}
			c, ok := m.selectedContainer()
			if !ok {
				m.infoBox = "No container selected"
				return m, nil
			}
			label, fn := "start", container.Start
			switch msg.String() {
			case keyStop:
				label, fn = "stop", container.Stop
			case keyRestart:
				label, fn = "restart", container.Restart
			}
			m.infoBox = fmt.Sprintf("Running %s on %s...", label, c.ID)
			return m, containerAction(label, c.ID, fn)
		case "tab":
			return m, m.focusPane((m.focus + 1) % paneCount)
		case "shift+tab":
			return m, m.focusPane((m.focus + paneCount - 1) % paneCount)
		case "q", "ctrl+c":
			return m, tea.Quit
		case "left", "right":
			// tabs belong to containers: usable from the containers list or
			// from the details panel while it shows a container
			if m.focus == paneContainers || (m.focus == paneInfo && m.source == paneContainers) {
				dir := 1
				if msg.String() == "left" {
					dir = -1
				}
				m.source = paneContainers
				return m, m.cycleTab(dir)
			}
		case "enter":
			switch m.focus {
			case paneImages:
				m.loadImageInfo()
			case paneContainers:
				// open the container and move the focus to the details panel
				m.source = paneContainers
				m.focusPane(paneInfo)
				return m, m.openContainerTab()
			case paneInfo:
				if m.source == paneContainers {
					return m, m.openContainerTab()
				}
			}
		}
	}

	switch m.focus {
	case paneContainers:
		before := m.containersTable.Cursor()
		prev, _ := m.selectedContainer()
		m.containersTable, cmd = m.containersTable.Update(msg)
		m.skipHeaders(before)
		if cur, _ := m.selectedContainer(); m.statsActive() && cur.ID != prev.ID {
			// show the newly selected container right away
			cmd = tea.Batch(cmd, m.startStats())
		}
	case paneImages:
		m.imageTable, cmd = m.imageTable.Update(msg)
	case paneInfo:
		if m.source == paneContainers && m.containerTab == containerLogsTab {
			m.logsViewport, cmd = m.logsViewport.Update(msg)
		}
	}
	return m, cmd
}

func (m *model) loadContainerTab() {
	containerSelected, ok := m.selectedContainer()
	if !ok {
		m.infoBox = "No container selected"
		return
	}

	if m.containerTab == containerStatsTab {
		return // stats are refreshed by the stats loop
	}

	if m.containerTab == containerLogsTab {
		logs, err := container.GetLogs(containerSelected.ID)
		if err != nil {
			m.infoBox = fmt.Sprintf("Error reading logs for container %s: %v", containerSelected.ID, err)
		} else {
			m.infoBox = logs
		}
		m.logsViewport.SetContent(m.infoBox)
		// always start from the latest log line
		m.logsViewport.GotoBottom()
		return
	}

	containerDetails, err := container.GetDetails(containerSelected.ID)
	if err != nil {
		m.infoBox = fmt.Sprintf("Error inspecting container %s: %v", containerSelected.ID, err)
		return
	}

	header := ""
	if containerDetails.Project != "" {
		header = fmt.Sprintf("Project: %s \nService: %s \n", containerDetails.Project, containerDetails.Service)
	}
	m.infoBox = header + fmt.Sprintf("ID: %s \nImage: %s \nCPU: %d \nMemory: %d \nNetworks: %s \nEnvironment: %s", containerDetails.ID, containerDetails.Image, containerDetails.CPU, containerDetails.Memory,
		lipgloss.JoinVertical(lipgloss.Left, containerDetails.Networks...),
		lipgloss.JoinVertical(lipgloss.Left, containerDetails.Environment...),
	)
}

func (m *model) loadImageInfo() {
	m.source = paneImages
	selectedRow := m.imageTable.SelectedRow()
	if len(selectedRow) == 0 {
		m.infoBox = "No image selected"
		return
	}

	imageName := selectedRow[0]
	imageDetails, err := image.GetDetails(imageName)
	if err != nil {
		m.infoBox = fmt.Sprintf("Error inspecting image %s: %v", imageName, err)
	} else {
		createdDataTime, _ := time.Parse(time.RFC3339, imageDetails.Created)
		// adjust to readable local date time (2025-05-29T16:02:07Z)
		localTime := createdDataTime.Local()
		formattedDateTime := localTime.Format("Mon, 02 Jan 2006 15:04:05 -07")
		// convert bytes to megabytes
		sizeMB := float64(imageDetails.Size) / (1024 * 1024)
		m.infoBox = fmt.Sprintf("Name: %s \nID: %s \nSize: %.2fMB \nCreated: %s", imageDetails.Name, imageDetails.Id, sizeMB, formattedDateTime)
	}
}

func (m model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if m.showHelp {
		return helpModal(m.width, m.height)
	}

	_, rightWidth, topHeight, bottomHeight := m.layout()

	tables := lipgloss.JoinVertical(lipgloss.Left,
		paneStyle(m.focus == paneContainers).Height(topHeight-2).MaxHeight(topHeight).Render(m.containersTable.View()),
		paneStyle(m.focus == paneImages).Height(bottomHeight-2).MaxHeight(bottomHeight).Render(m.imageTable.View()),
	)

	infoBoxStyle := paneStyle(m.focus == paneInfo).
		Width(rightWidth-2).
		Height(m.height-2).
		MaxHeight(m.height).
		Padding(0, 2)

	// the tab bar is always visible, whichever panel has the focus
	infoBox := lipgloss.JoinVertical(lipgloss.Left,
		m.containerTabs(),
		lipgloss.NewStyle().MaxHeight(max(1, m.height-3)).Render(m.infoBox),
	)
	if m.source == paneContainers {
		var content string
		switch m.containerTab {
		case containerLogsTab:
			// the viewport already renders only the visible lines; just clip
			// long lines so they cannot break the layout
			logs := lipgloss.NewStyle().MaxWidth(m.logsViewport.Width).Render(m.logsViewport.View())
			bar := scrollbar(m.logsViewport.Height, m.logsViewport.TotalLineCount(), m.logsViewport.YOffset)
			content = lipgloss.JoinHorizontal(lipgloss.Top, logs, bar)
		case containerStatsTab:
			w := max(1, rightWidth-6)
			content = lipgloss.NewStyle().MaxWidth(w).MaxHeight(max(1, m.height-3)).Render(m.statsView(w))
		default:
			content = lipgloss.NewStyle().MaxHeight(max(1, m.height-3)).Render(m.infoBox)
		}
		infoBox = lipgloss.JoinVertical(lipgloss.Left,
			m.containerTabs(),
			content,
		)
	}

	return lipgloss.JoinHorizontal(lipgloss.Top,
		tables,
		infoBoxStyle.Render(infoBox),
	)
}

// statsView renders the resource usage of the selected container.
func (m model) statsView(width int) string {
	c, ok := m.selectedContainer()
	if !ok {
		return "No container selected"
	}
	if m.statsID != c.ID {
		return "Loading stats..."
	}
	// while the container is stopped or restarting the CLI has no samples.
	// Keep the last numbers on screen (dimmed notice) and keep polling, so the
	// stats come back by themselves.
	notice := ""
	if m.statsErr != nil {
		msg := "Stats unavailable: " + m.statsErr.Error()
		if errors.Is(m.statsErr, container.ErrNotRunning) {
			msg = "Container not running, waiting for it..."
		}
		if !m.hasStats {
			return msg
		}
		notice = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render(msg + " (showing last sample)")
	}

	s := m.stats
	barWidth := min(max(width-16, 10), 40)
	label := lipgloss.NewStyle().Foreground(lipgloss.Color("240")).Width(8)

	memFrac := 0.0
	if s.MemoryLimitBytes > 0 {
		memFrac = float64(s.MemoryUsageBytes) / float64(s.MemoryLimitBytes)
	}

	lines := []string{
		label.Render("CPU") + progressBar(s.CPUUtilization, barWidth) + fmt.Sprintf(" %5.1f%%", s.CPUPercent()),
		label.Render("Memory") + progressBar(memFrac, barWidth) + fmt.Sprintf(" %5.1f%%", memFrac*100),
		label.Render("") + fmt.Sprintf("%s / %s", formatBytes(s.MemoryUsageBytes), formatBytes(s.MemoryLimitBytes)),
		"",
		label.Render("Network") + fmt.Sprintf("↓ %s   ↑ %s", formatBytes(s.NetworkRxBytes), formatBytes(s.NetworkTxBytes)),
		label.Render("Disk") + fmt.Sprintf("read %s   write %s", formatBytes(s.BlockReadBytes), formatBytes(s.BlockWriteBytes)),
		label.Render("Procs") + fmt.Sprintf("%d", s.NumProcesses),
		"",
	}
	if notice != "" {
		lines = append(lines, notice)
	} else {
		lines = append(lines, label.Render("")+"live")
	}
	return strings.Join(lines, "\n")
}

// progressBar renders frac (0..1, clamped) as a bar of the given width. The
// color goes green, yellow, red as the value grows.
func progressBar(frac float64, width int) string {
	frac = min(max(frac, 0), 1)
	filled := int(frac*float64(width) + 0.5)
	color := "42"
	switch {
	case frac >= 0.85:
		color = "196"
	case frac >= 0.6:
		color = "220"
	}
	on := lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(strings.Repeat("█", filled))
	off := lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Render(strings.Repeat("░", width-filled))
	return on + off
}

// formatBytes renders a byte count with binary units (KiB, MiB, ...).
func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	v, exp := float64(b)/unit, 0
	for v >= unit && exp < 3 {
		v /= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", v, "KMGT"[exp])
}

func (m model) containerTabs() string {
	activeTab := lipgloss.NewStyle().
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("57")).
		Bold(true).
		Padding(0, 1)
	inactiveTab := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240")).
		Padding(0, 1)

	headers := make([]string, 0, len(containerTabs)+1)
	for _, t := range containerTabs {
		if t == m.containerTab && m.source == paneContainers {
			headers = append(headers, activeTab.Render(t))
		} else {
			headers = append(headers, inactiveTab.Render(t))
		}
	}
	headers = append(headers, inactiveTab.Render(keyHelp+" help"))
	return lipgloss.JoinHorizontal(lipgloss.Left, headers...)
}

func main() {
	// containers table
	containers, err := container.ListAll()
	if err != nil {
		fmt.Println("Error listing containers:", err)
	}

	containerColumns := []table.Column{
		{Title: "Containers", Width: 22},
		{Title: "", Width: 9},
	}

	containersTable := table.New(
		table.WithColumns(containerColumns),
		table.WithFocused(true),
		table.WithHeight(5),
	)

	styleContainers := table.DefaultStyles()
	styleContainers.Header = styleContainers.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	styleContainers.Selected = styleContainers.Selected.
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("57")).
		Bold(false)
	containersTable.SetStyles(styleContainers)

	// Images table
	images, err := image.ListAll()
	if err != nil {
		fmt.Println("Error listing images:", err)
	}

	imageRows := []table.Row{}
	for _, image := range images {
		imageRows = append(imageRows, table.Row{image.Name, image.Tag})
	}

	imageColumns := []table.Column{
		{Title: "Images", Width: 10},
		{Title: "", Width: 25},
	}

	imageTable := table.New(
		table.WithColumns(imageColumns),
		table.WithRows(imageRows),
		table.WithFocused(false),
		table.WithHeight(5),
	)

	styleImages := table.DefaultStyles()
	styleImages.Header = styleImages.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	styleImages.Selected = styleImages.Selected.
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("201")).
		Bold(false)
	imageTable.SetStyles(styleImages)

	m := model{
		containersTable: containersTable,
		imageTable:      imageTable,
		images:          images,
		containerTab:    containerInfoTab,
		logsViewport:    viewport.New(infoBoxWidth, infoBoxRows),
	}
	m.setContainers(containers)
	if _, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run(); err != nil {
		fmt.Println("Error running program:", err)
		os.Exit(1)
	}
}

// shortcut is the single source of truth for key bindings: the help modal is
// generated from this list, so adding a shortcut here documents it.
type shortcut struct {
	keys  string
	desc  string
	group string
}

const (
	keyHelp    = "?"
	keyRestart = "r"
	keyStop    = "s"
	keyStart   = "u"
)

var shortcuts = []shortcut{
	{"↑/↓", "Move selection / scroll logs", "Navigation"},
	{"tab, shift+tab", "Next / previous panel", "Navigation"},
	{"click", "Focus a panel with the mouse", "Navigation"},
	{"enter", "Load details of the selection", "Navigation"},
	{"←/→", "Switch Info / Logs / Stats tab", "Navigation"},
	{keyStart, "Start container", "Container"},
	{keyStop, "Stop container", "Container"},
	{keyRestart, "Restart container", "Container"},
	{keyHelp, "Show / hide this help", "General"},
	{"q, ctrl+c", "Quit", "General"},
}

func helpModal(width, height int) string {
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Render("Keyboard shortcuts")
	keyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("57")).Bold(true).Width(16)
	groupStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("240")).Bold(true)

	var b strings.Builder
	b.WriteString(title + "\n")
	last := ""
	for _, s := range shortcuts {
		if s.group != last {
			b.WriteString("\n" + groupStyle.Render(s.group) + "\n")
			last = s.group
		}
		b.WriteString(keyStyle.Render(s.keys) + s.desc + "\n")
	}
	b.WriteString("\n" + groupStyle.Render("esc or ? to close"))

	box := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("57")).
		Padding(1, 3).
		Render(b.String())
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

// scrollbar renders a one-column vertical scrollbar of the given height. The
// thumb size is proportional to the visible part of the content and its
// position follows the scroll offset.
func scrollbar(height, total, offset int) string {
	if height < 1 {
		return ""
	}
	track := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	thumb := lipgloss.NewStyle().Foreground(lipgloss.Color("57"))

	thumbSize, thumbPos := height, 0
	if total > height {
		thumbSize = max(1, height*height/total)
		maxOffset := total - height
		offset = min(max(offset, 0), maxOffset)
		thumbPos = (offset*(height-thumbSize) + maxOffset/2) / maxOffset
	}

	lines := make([]string, height)
	for i := range lines {
		if i >= thumbPos && i < thumbPos+thumbSize {
			lines[i] = thumb.Render("█")
		} else {
			lines[i] = track.Render("│")
		}
	}
	return strings.Join(lines, "\n")
}
