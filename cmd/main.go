package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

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
	shownRows       []table.Row
	pending         map[string]string // container ID -> transient state while an action runs
	settling        map[string]bool   // actions that ended; their transient state stays until the next list arrives
	listGen         int               // bumped when an action ends, to drop stale list answers and ticks

	imageTable table.Model
	images     []image.Image

	infoBox string

	containerTab string
	logsViewport viewport.Model

	// live logs: follow starts the stream (container.FollowLogs, replaceable
	// in tests); stream is the one currently open, logLines its last lines.
	follow   followFunc
	stream   *logStream
	logGen   int // bumped whenever the stream changes, to drop stale chunks
	logLines []string
	logsErr  string

	// wrapped logs: logWrap caches the rows of every raw line for width
	// logWrapW; logRows is the flattened list the viewport scrolls over and
	// logStarts[i] the first row of raw line i (one extra entry ends the list).
	logWrap   [][]logRow
	logWrapW  int
	logRows   []logRow
	logStarts []int

	// selection of logs text. Positions name a raw line, a row of its wrap and
	// a column, so they stay on the same text while lines arrive or the user
	// scrolls. logSel is set once the mouse moved away from the press cell.
	copy      func(string) error // clipboard (replaceable in tests)
	logSel    bool
	logDrag   bool // the left button is held after a press on the logs text
	logAnchor logPos
	logHead   logPos
	logNotice string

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

// logRow is one screen row of a (possibly wrapped) raw log line.
type logRow struct {
	text  string // as rendered, may carry ANSI codes
	plain string // text without ANSI codes
	width int    // display width of plain
	line  int    // index of the raw line (filled when rows are flattened)
	sub   int    // position of this row inside the wrap of its raw line
}

// logPos is a cell of the logs text: raw line, row within its wrap, column.
type logPos struct{ line, sub, col int }

func (p logPos) less(q logPos) bool {
	if p.line != q.line {
		return p.line < q.line
	}
	if p.sub != q.sub {
		return p.sub < q.sub
	}
	return p.col < q.col
}

// logCopiedMsg is the answer of the clipboard command.
type logCopiedMsg struct {
	lines int
	err   error
}

const (
	sgrReverse   = "\x1b[7m"
	sgrNoReverse = "\x1b[27m"
)

// wrapRows hard-wraps one raw line to width display cells (ANSI and wide
// characters aware). An empty line is one empty row.
func wrapRows(s string, width int) []logRow {
	parts := strings.Split(ansi.Hardwrap(s, max(1, width), true), "\n")
	rows := make([]logRow, len(parts))
	for i, p := range parts {
		plain := ansi.Strip(p)
		rows[i] = logRow{text: p, plain: plain, width: ansi.StringWidth(plain), sub: i}
	}
	return rows
}

// selCols returns the half-open range of cells of row r covered by a selection
// from (r1,c1) to (r2,c2), both ends included.
func selCols(width, r, r1, c1, r2, c2 int) (a, b int) {
	a, b = 0, width
	if r == r1 {
		a = min(c1, width)
	}
	if r == r2 {
		b = min(b, c2+1)
	}
	return a, max(a, b)
}

// selectionText returns the text of a selection. Rows that continue a wrapped
// line are joined without a newline; trailing spaces are trimmed where a line
// ends and at the end of the text.
func selectionText(rows []logRow, r1, c1, r2, c2 int) string {
	var lines []string
	var cur strings.Builder
	flush := func() {
		lines = append(lines, strings.TrimRight(cur.String(), " "))
		cur.Reset()
	}
	for r := max(r1, 0); r <= r2 && r < len(rows); r++ {
		if a, b := selCols(rows[r].width, r, r1, c1, r2, c2); a < b {
			cur.WriteString(ansi.Cut(rows[r].plain, a, b))
		}
		if r < r2 && r+1 < len(rows) && rows[r+1].line != rows[r].line {
			flush()
		}
	}
	flush()
	return strings.Join(lines, "\n")
}

// highlightRow shows the cells [a,b) of a row in reverse video.
func highlightRow(text string, a, b, width int) string {
	return ansi.Cut(text, 0, a) + sgrReverse + ansi.Strip(ansi.Cut(text, a, b)) + sgrNoReverse + ansi.Cut(text, b, width)
}

// defaultCopy puts text in the system clipboard: pbcopy on macOS, an OSC 52
// escape sequence (understood by most terminals, also over ssh) otherwise.
func defaultCopy(text string) error {
	if runtime.GOOS == "darwin" {
		if path, err := exec.LookPath("pbcopy"); err == nil {
			cmd := exec.Command(path)
			cmd.Stdin = strings.NewReader(text)
			return cmd.Run()
		}
	}
	termenv.NewOutput(os.Stdout).Copy(text)
	return nil
}

func copyCmd(copyFn func(string) error, text string) tea.Cmd {
	lines := strings.Count(text, "\n") + 1
	return func() tea.Msg {
		if copyFn == nil {
			return logCopiedMsg{err: errors.New("no clipboard available")}
		}
		return logCopiedMsg{lines: lines, err: copyFn(text)}
	}
}

// followFunc streams the logs of a container until ctx is cancelled.
type followFunc func(ctx context.Context, id string, tail int, send func(string)) error

const (
	// logBatchWindow is how long the UI waits to group log lines into one
	// redraw. Chatty containers would otherwise redraw once per line.
	logBatchWindow = 50 * time.Millisecond
	logBatchMax    = 1000
)

// logStream is one open `logs --follow` process.
type logStream struct {
	id      string
	started string // StartedAt of the container when the stream was opened
	gen     int
	cancel  context.CancelFunc
	ch      chan string
	err     error // set before ch is closed
	ended   bool  // set by Update once the stream finished
}

// logChunkMsg carries the lines that arrived within one batch window.
type logChunkMsg struct {
	gen   int
	lines []string
	done  bool  // the stream ended after these lines
	err   error // why it ended, when it did not end by cancellation
}

// waitLogs blocks until a line arrives, then keeps collecting for
// logBatchWindow (or logBatchMax lines) and delivers everything as one message.
func waitLogs(s *logStream) tea.Cmd {
	return func() tea.Msg {
		line, ok := <-s.ch
		if !ok {
			return logChunkMsg{gen: s.gen, done: true, err: s.err}
		}
		lines := []string{line}
		timer := time.NewTimer(logBatchWindow)
		defer timer.Stop()
		for len(lines) < logBatchMax {
			select {
			case l, ok := <-s.ch:
				if !ok {
					return logChunkMsg{gen: s.gen, lines: lines, done: true, err: s.err}
				}
				lines = append(lines, l)
			case <-timer.C:
				return logChunkMsg{gen: s.gen, lines: lines}
			}
		}
		return logChunkMsg{gen: s.gen, lines: lines}
	}
}

// logsActive reports whether the logs tab of a container is visible.
func (m model) logsActive() bool {
	return m.source == paneContainers && m.containerTab == containerLogsTab
}

// stopLogs closes the stream and invalidates anything it still has in flight.
func (m *model) stopLogs() {
	if m.stream != nil {
		m.stream.cancel()
		m.stream = nil
	}
	m.logGen++
}

// syncLogs makes the open stream match what the screen needs: the logs of the
// selected container while the logs tab is visible, nothing otherwise. It also
// reopens the stream (clearing the panel) when the container was restarted,
// because the CLI starts a fresh log then. Update calls it after every message.
func (m *model) syncLogs() tea.Cmd {
	if m.follow == nil {
		return nil
	}
	var want container.Container
	if m.logsActive() {
		want, _ = m.selectedContainer()
	}
	if want.ID == "" {
		if m.stream != nil {
			m.stopLogs()
		}
		return nil
	}
	if s := m.stream; s != nil && s.id == want.ID && s.started == want.StartedAt {
		return nil // already following this run of this container
	}

	m.stopLogs()
	ctx, cancel := context.WithCancel(context.Background())
	s := &logStream{id: want.ID, started: want.StartedAt, gen: m.logGen, cancel: cancel, ch: make(chan string, 1024)}
	m.stream = s
	m.logLines, m.logsErr = nil, ""
	m.logWrap, m.logRows, m.logStarts = nil, nil, nil
	m.clearSelection()
	m.logNotice = ""
	m.logsViewport.SetContent("")

	follow := m.follow
	return func() tea.Msg {
		go func() {
			err := follow(ctx, s.id, container.LogTailLines, func(line string) {
				select {
				case s.ch <- line:
				case <-ctx.Done():
				}
			})
			s.err = err
			close(s.ch)
		}()
		return waitLogs(s)()
	}
}

// appendLogs adds lines to the buffer (last LogTailLines kept) and refreshes
// the viewport. It follows the end only when the user is already there; when
// they scrolled up it keeps the same text on screen even if old lines were
// trimmed. A selection moves with its text and is cleared if it was trimmed.
func (m *model) appendLogs(lines []string) {
	atBottom := m.logsViewport.AtBottom()
	topLine, topSub, hasTop := m.logTop()

	for _, l := range lines {
		m.logLines = append(m.logLines, strings.ReplaceAll(l, "\t", "    "))
	}
	dropped := 0
	if over := len(m.logLines) - container.LogTailLines; over > 0 {
		m.logLines = append([]string(nil), m.logLines[over:]...)
		m.logWrap = m.logWrap[min(over, len(m.logWrap)):]
		dropped = over
	}
	if dropped > 0 && (m.logSel || m.logDrag) {
		m.logAnchor.line -= dropped
		m.logHead.line -= dropped
		if m.logAnchor.line < 0 || m.logHead.line < 0 {
			m.clearSelection()
		}
	}
	m.renderLogs()
	switch {
	case atBottom:
		m.logsViewport.GotoBottom()
	case hasTop:
		m.restoreTop(topLine-dropped, topSub)
	}
}

// logTop returns the raw line and wrap row shown at the top of the viewport.
func (m model) logTop() (line, sub int, ok bool) {
	if y := m.logsViewport.YOffset; y >= 0 && y < len(m.logRows) {
		return m.logRows[y].line, m.logRows[y].sub, true
	}
	return 0, 0, false
}

// restoreTop scrolls so that row sub of raw line is at the top again.
func (m *model) restoreTop(line, sub int) {
	if line < 0 || line+1 >= len(m.logStarts) {
		m.logsViewport.SetYOffset(0)
		return
	}
	n := m.logStarts[line+1] - m.logStarts[line]
	m.logsViewport.SetYOffset(m.logStarts[line] + min(sub, max(0, n-1)))
}

// wrapLogs brings the wrap cache in line with logLines: only new lines are
// wrapped unless the width changed.
func (m *model) wrapLogs() {
	w := m.logsViewport.Width
	if m.logWrapW != w || len(m.logWrap) > len(m.logLines) {
		m.logWrap, m.logWrapW = nil, w
	}
	for len(m.logWrap) < len(m.logLines) {
		m.logWrap = append(m.logWrap, wrapRows(m.logLines[len(m.logWrap)], w))
	}
}

// renderLogs flattens the wrapped lines (and the end notice) into rows and
// puts them in the viewport.
func (m *model) renderLogs() {
	m.wrapLogs()
	rows := make([]logRow, 0, len(m.logRows))
	starts := make([]int, 0, len(m.logWrap)+2)
	add := func(line int, wrapped []logRow) {
		starts = append(starts, len(rows))
		for _, r := range wrapped {
			r.line = line
			rows = append(rows, r)
		}
	}
	for i, wrapped := range m.logWrap {
		add(i, wrapped)
	}
	if m.logsErr != "" {
		add(len(m.logLines), wrapRows("— "+m.logsErr+" —", m.logsViewport.Width))
	}
	starts = append(starts, len(rows))
	m.logRows, m.logStarts = rows, starts

	var text strings.Builder
	for i, r := range rows {
		if i > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(r.text)
	}
	m.logsViewport.SetContent(text.String())
}

// clearSelection forgets the selection (the copied notice stays).
func (m *model) clearSelection() {
	m.logSel, m.logDrag = false, false
	m.logAnchor, m.logHead = logPos{}, logPos{}
}

// rowOf returns the row index of a selection position.
func (m model) rowOf(p logPos) (int, bool) {
	if p.line < 0 || p.line+1 >= len(m.logStarts) {
		return 0, false
	}
	r := m.logStarts[p.line] + p.sub
	if r >= m.logStarts[p.line+1] {
		return 0, false
	}
	return r, true
}

// selRange returns the selection as ordered (row, column) ends.
func (m model) selRange() (r1, c1, r2, c2 int, ok bool) {
	if !m.logSel {
		return
	}
	a, b := m.logAnchor, m.logHead
	if b.less(a) {
		a, b = b, a
	}
	r1, ok1 := m.rowOf(a)
	r2, ok2 := m.rowOf(b)
	return r1, a.col, r2, b.col, ok1 && ok2
}

// logsTextVisible reports whether the logs rows are on screen.
func (m model) logsTextVisible() bool {
	return m.logsActive() && !m.showHelp && (len(m.logLines) > 0 || m.logsErr != "")
}

// logOrigin is the screen cell of the first logs cell: left column, panel
// border (1) and padding (2); border (1) and tab bar (1).
func (m model) logOrigin() (x, y int) {
	leftW, _, _, _ := m.layout()
	return leftW + 3, 2
}

// logPosAt maps a screen cell of the logs text to a position.
func (m model) logPosAt(x, y int) (logPos, bool) {
	x0, y0 := m.logOrigin()
	col, rel := x-x0, y-y0
	row := m.logsViewport.YOffset + rel
	if col < 0 || col >= m.logsViewport.Width || rel < 0 || rel >= m.logsViewport.Height || row >= len(m.logRows) {
		return logPos{}, false
	}
	return logPos{m.logRows[row].line, m.logRows[row].sub, col}, true
}

// dragPos maps a cell to a position while the button is held, clamping to the
// logs area. Above or below it the viewport scrolls one row per mouse event
// and the position is the first or last visible row.
func (m *model) dragPos(x, y int, scroll bool) logPos {
	x0, y0 := m.logOrigin()
	h, w := m.logsViewport.Height, m.logsViewport.Width
	rel, col := y-y0, min(max(x-x0, 0), w-1)
	switch {
	case rel < 0:
		if scroll {
			m.logsViewport.ScrollUp(1)
		}
		rel, col = 0, 0
	case rel >= h:
		if scroll {
			m.logsViewport.ScrollDown(1)
		}
		rel, col = h-1, w-1
	}
	row := m.logsViewport.YOffset + rel
	if row >= len(m.logRows) {
		row, col = len(m.logRows)-1, w-1
	}
	row = max(row, 0)
	if len(m.logRows) == 0 {
		return logPos{}
	}
	return logPos{m.logRows[row].line, m.logRows[row].sub, col}
}

// logsMouse handles the left button on the logs text: press starts a
// selection, motion extends it and release copies it.
func (m *model) logsMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg.Action {
	case tea.MouseActionPress:
		m.clearSelection()
		m.logNotice = ""
		if pos, ok := m.logPosAt(msg.X, msg.Y); ok {
			m.logDrag, m.logAnchor, m.logHead = true, pos, pos
		}
	case tea.MouseActionMotion:
		if msg.Button != tea.MouseButtonLeft {
			m.logDrag = false
			return nil
		}
		m.logHead = m.dragPos(msg.X, msg.Y, true)
		m.logSel = m.logHead != m.logAnchor
	case tea.MouseActionRelease:
		m.logHead = m.dragPos(msg.X, msg.Y, false)
		m.logDrag = false
		m.logSel = m.logHead != m.logAnchor
		if r1, c1, r2, c2, ok := m.selRange(); ok {
			if text := selectionText(m.logRows, r1, c1, r2, c2); text != "" {
				return copyCmd(m.copy, text)
			}
		}
	}
	return nil
}

// logsView renders the visible rows, with the selection in reverse video.
func (m model) logsView() string {
	w, h := m.logsViewport.Width, m.logsViewport.Height
	top := min(max(m.logsViewport.YOffset, 0), len(m.logRows))
	end := min(top+h, len(m.logRows))
	r1, c1, r2, c2, sel := m.selRange()
	lines := make([]string, 0, end-top)
	for r := top; r < end; r++ {
		text := m.logRows[r].text
		if sel && r >= r1 && r <= r2 {
			if a, b := selCols(m.logRows[r].width, r, r1, c1, r2, c2); a < b {
				text = highlightRow(text, a, b, m.logRows[r].width)
			}
		}
		lines = append(lines, text)
	}
	return lipgloss.NewStyle().Width(w).Height(h).MaxWidth(w).MaxHeight(h).Render(strings.Join(lines, "\n"))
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
	if m.containerTab == containerLogsTab {
		m.stopLogs() // enter reloads: syncLogs opens a fresh stream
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

// listInterval is the pause between the end of one list refresh and the start
// of the next. `container list` takes ~20ms, so polling is cheap and keeps the
// panel in sync with changes made outside the app (compose up, other shell).
const listInterval = time.Second

type listTickMsg struct{ gen int }

type listMsg struct {
	gen        int
	containers []container.Container
	err        error
}

// listTick waits listInterval and then asks for a refresh. The generation
// makes ticks of a replaced loop harmless, so only one loop is ever alive.
func listTick(gen int) tea.Cmd {
	return tea.Tick(listInterval, func(time.Time) tea.Msg { return listTickMsg{gen} })
}

// fetchListCmd reads the container list off the UI goroutine. gen lets Update
// discard an answer that was requested before an action finished.
func fetchListCmd(gen int) tea.Cmd {
	return func() tea.Msg {
		cs, err := container.ListAll()
		return listMsg{gen: gen, containers: cs, err: err}
	}
}

// Transient states shown while an action is running, before the CLI reports
// the final one.
const (
	stateStarting   = "starting"
	stateStopping   = "stopping"
	stateRestarting = "restarting"
)

// action describes a container operation bound to a key.
type action struct {
	label   string // used in messages
	pending string // transient state shown in the list
	run     func(id string) error
}

var actions = map[string]action{
	keyStart:   {"start", stateStarting, container.Start},
	keyStop:    {"stop", stateStopping, container.Stop},
	keyRestart: {"restart", stateRestarting, container.Restart},
}

// stateOf is the state shown for a container: the transient one while an
// action runs on it, the CLI's otherwise.
func stateOf(c container.Container, pending map[string]string) string {
	if st, ok := pending[c.ID]; ok {
		return st
	}
	return c.State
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
func buildRows(containers []container.Container, pending map[string]string) ([]listRow, []table.Row) {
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
			if stateOf(containers[i], pending) == "running" {
				running++
			}
		}
		rows = append(rows, listRow{header: true})
		tableRows = append(tableRows, table.Row{"▾ " + title, fmt.Sprintf("%d/%d up", running, len(idxs))})
		for _, i := range idxs {
			c := containers[i]
			state := stateOf(c, pending)
			dot := "○"
			switch state {
			case "running":
				dot = "●"
			case stateStarting, stateStopping, stateRestarting:
				dot = "◐"
			}
			rows = append(rows, listRow{idx: i})
			tableRows = append(tableRows, table.Row{"  " + dot + " " + c.Name, state})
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
	m.rows, tableRows = buildRows(containers, m.pending)
	if reflect.DeepEqual(tableRows, m.shownRows) {
		return // nothing visible changed: keep scroll position, skip the redraw
	}
	m.shownRows = tableRows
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

	m.containersTable.SetColumns(tableColumns(m.containersTable.Columns(), leftWidth-2, leftWidth-2-14))
	m.imageTable.SetColumns(tableColumns(m.imageTable.Columns(), leftWidth-2, (leftWidth-2)*6/10))
	m.containersTable.SetHeight(max(3, topHeight-2))
	m.imageTable.SetHeight(max(3, bottomHeight-2))

	// info box: border (2) + horizontal padding (4); tabs row (1) + border (2)
	// 1 column is reserved for the scrollbar
	wasAtBottom := m.logsViewport.AtBottom()
	topLine, topSub, hasTop := m.logTop()
	oldWidth := m.logsViewport.Width
	m.logsViewport.Width = max(1, rightWidth-7)
	m.logsViewport.Height = max(1, height-3)
	m.clearSelection() // positions refer to the old wrap
	if m.logsViewport.Width != oldWidth {
		m.renderLogs() // re-wrap
		if !wasAtBottom && hasTop {
			m.restoreTop(topLine, topSub)
		}
	}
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
	return listTick(m.listGen)
}

// Update runs the message handler and then reconciles the log stream with the
// resulting state, so no handler has to remember to open or close it.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	nm, ok := next.(model)
	if !ok {
		return next, cmd
	}
	return nm, tea.Batch(cmd, nm.syncLogs())
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case logChunkMsg:
		if msg.gen != m.logGen || m.stream == nil {
			return m, nil // chunk of a stream that was replaced or closed
		}
		m.appendLogs(msg.lines)
		if msg.done {
			m.stream.ended = true
			if msg.err != nil {
				m.logsErr = "log stream ended: " + msg.err.Error()
				m.renderLogs()
			}
			return m, nil
		}
		return m, waitLogs(m.stream)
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
		if m.logDrag && (msg.Action == tea.MouseActionMotion || msg.Action == tea.MouseActionRelease) {
			return m, m.logsMouse(msg)
		}
		m.logDrag = false // a new press or a wheel turn means the drag is over
		p, ok := m.paneAt(msg.X, msg.Y)
		if !ok {
			return m, nil
		}
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			cmd = m.focusPane(p)
			if p == paneInfo && m.logsTextVisible() {
				return m, tea.Batch(cmd, m.logsMouse(msg))
			}
			return m, cmd
		}
		// wheel over the logs scrolls them, whatever panel has the focus
		if p == paneInfo && m.source == paneContainers && m.containerTab == containerLogsTab {
			m.logsViewport, cmd = m.logsViewport.Update(msg)
		}
		return m, cmd
	case logCopiedMsg:
		if msg.err != nil {
			m.logNotice = "Copy failed: " + msg.err.Error()
		} else if msg.lines == 1 {
			m.logNotice = "Copied 1 line"
		} else {
			m.logNotice = fmt.Sprintf("Copied %d lines", msg.lines)
		}
		return m, nil
	case listTickMsg:
		if msg.gen != m.listGen {
			return m, nil // tick of a replaced loop
		}
		return m, fetchListCmd(m.listGen)
	case listMsg:
		if msg.gen != m.listGen {
			// requested before an action finished: it may show the old state.
			// The reply to the refresh asked by actionDoneMsg follows.
			return m, nil
		}
		// the answer is newer than every finished action: their transient
		// states can go now, so the row never flashes the old state
		for id := range m.settling {
			delete(m.pending, id)
			delete(m.settling, id)
		}
		// a failed refresh keeps the last known list; the next tick retries
		if msg.err == nil {
			m.setContainers(msg.containers)
		} else {
			m.setContainers(m.containers)
		}
		return m, listTick(m.listGen)
	case actionDoneMsg:
		if msg.err != nil {
			m.infoBox = fmt.Sprintf("Failed to %s %s: %v", msg.label, msg.id, msg.err)
		} else {
			m.infoBox = fmt.Sprintf("Container %s: %s done", msg.id, msg.label)
		}
		// keep the transient state until the fresh list arrives (settling)
		if m.settling == nil {
			m.settling = map[string]bool{}
		}
		m.settling[msg.id] = true
		m.listGen++
		// the old loop's tick and answer are now stale and die by themselves;
		// this refresh starts the only loop that stays alive
		return m, fetchListCmd(m.listGen)
	case tea.KeyMsg:
		if m.showHelp {
			switch msg.String() {
			case keyHelp, "esc":
				m.showHelp = false
			case "q", "ctrl+c":
				m.stopLogs()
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
			if _, busy := m.pending[c.ID]; busy && !m.settling[c.ID] {
				return m, nil // one action at a time per container
			}
			a := actions[msg.String()]
			if m.pending == nil {
				m.pending = map[string]string{}
			}
			m.pending[c.ID] = a.pending
			delete(m.settling, c.ID)
			m.setContainers(m.containers) // show the transient state now
			m.infoBox = fmt.Sprintf("Running %s on %s...", a.label, c.ID)
			return m, containerAction(a.label, c.ID, a.run)
		case "esc":
			if m.focus == paneInfo && (m.logSel || m.logDrag) {
				m.clearSelection()
				return m, nil
			}
		case "tab":
			return m, m.focusPane((m.focus + 1) % paneCount)
		case "shift+tab":
			return m, m.focusPane((m.focus + paneCount - 1) % paneCount)
		case "q", "ctrl+c":
			m.stopLogs()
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

	if m.containerTab == containerStatsTab || m.containerTab == containerLogsTab {
		return // stats and logs are fed by their own streams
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
			if len(m.logLines) == 0 && m.logsErr == "" {
				content = lipgloss.NewStyle().Foreground(lipgloss.Color("240")).Render("Waiting for logs...")
				break
			}
			logs := m.logsView()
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
	if m.logNotice != "" && m.logsActive() {
		// room left in the panel (width - border - padding), minus the tabs
		_, rightWidth, _, _ := m.layout()
		room := rightWidth - 6 - lipgloss.Width(lipgloss.JoinHorizontal(lipgloss.Left, headers...)) - 2
		if room >= 4 {
			notice := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Padding(0, 1)
			headers = append(headers, notice.Render(ansi.Truncate(m.logNotice, room, "…")))
		}
	}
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
		{Title: "", Width: 10},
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
		follow:          container.FollowLogs,
		copy:            defaultCopy,
	}
	m.setContainers(containers)
	final, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	if fm, ok := final.(model); ok {
		fm.stopLogs() // never leave a `container logs --follow` behind
	}
	if err != nil {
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
	{"drag", "Select logs text and copy it", "Logs"},
	{"esc", "Clear the logs selection", "Logs"},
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
