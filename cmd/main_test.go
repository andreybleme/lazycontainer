package main

import (
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	container "lazycontainer/pkg/container"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
)

func TestLoadImageInfoWithoutSelectedImage(t *testing.T) {
	m := model{
		imageTable: table.New(
			table.WithColumns([]table.Column{{Title: "Images", Width: 10}}),
			table.WithRows([]table.Row{}),
		),
	}

	m.loadImageInfo()

	if m.infoBox != "No image selected" {
		t.Fatalf("infoBox = %q, want %q", m.infoBox, "No image selected")
	}
}

func TestViewFillsTerminal(t *testing.T) {
	cols := []table.Column{{Title: "Containers", Width: 10}, {Title: "", Width: 25}}
	icols := []table.Column{{Title: "Images", Width: 10}, {Title: "", Width: 25}}
	m := model{
		containersTable: table.New(table.WithColumns(cols), table.WithFocused(true)),
		imageTable:      table.New(table.WithColumns(icols)),
		containerTab:    containerInfoTab,
		logsViewport:    viewport.New(10, 10),
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {200, 60}} {
		m.resize(size[0], size[1])
		out := m.View()
		if h := lipgloss.Height(out); h != size[1] {
			t.Errorf("%v: height = %d", size, h)
		}
		if w := lipgloss.Width(out); w != size[0] {
			t.Errorf("%v: width = %d", size, w)
		}
	}
}

func TestLogsStartAtBottom(t *testing.T) {
	m := model{logsViewport: viewport.New(20, 5)}
	m.logsViewport.SetContent("1\n2\n3\n4\n5\n6\n7\n8\n9\n10")
	m.logsViewport.GotoBottom()
	if !m.logsViewport.AtBottom() {
		t.Fatal("viewport should be at bottom")
	}
	m.resize(100, 30)
	if !m.logsViewport.AtBottom() {
		t.Fatal("resize should keep viewport at bottom")
	}
}

func TestHelpModalListsEveryShortcut(t *testing.T) {
	out := helpModal(100, 40)
	for _, s := range shortcuts {
		if !strings.Contains(out, s.desc) || !strings.Contains(out, s.keys) {
			t.Errorf("help missing %q / %q", s.keys, s.desc)
		}
	}
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 100 {
		t.Errorf("modal size = %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
}

func TestHelpToggleAndActionKeys(t *testing.T) {
	m := model{
		containersTable: table.New(table.WithColumns([]table.Column{{Title: "C", Width: 5}}), table.WithFocused(true)),
		width:           100, height: 40,
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
	m = next.(model)
	if !m.showHelp {
		t.Fatal("? should open help")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(model)
	if m.showHelp {
		t.Fatal("esc should close help")
	}
	// no containers: action keys must not run commands
	for _, k := range []string{keyStart, keyStop, keyRestart} {
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		if cmd != nil || next.(model).infoBox != "No container selected" {
			t.Errorf("%s with empty list: cmd=%v info=%q", k, cmd != nil, next.(model).infoBox)
		}
	}
}

func TestScrollbarThumb(t *testing.T) {
	thumbRows := func(bar string) (first, count int) {
		first = -1
		for i, l := range strings.Split(bar, "\n") {
			if strings.Contains(l, "█") {
				if first < 0 {
					first = i
				}
				count++
			}
		}
		return
	}
	// content fits: thumb fills the track
	if _, n := thumbRows(scrollbar(10, 5, 0)); n != 10 {
		t.Errorf("fits: thumb rows = %d, want 10", n)
	}
	// 100 lines in 10 rows: small thumb, top then bottom
	first, n := thumbRows(scrollbar(10, 100, 0))
	if first != 0 || n != 1 {
		t.Errorf("top: first=%d n=%d", first, n)
	}
	first, _ = thumbRows(scrollbar(10, 100, 90))
	if first != 9 {
		t.Errorf("bottom: first=%d, want 9", first)
	}
	if h := lipgloss.Height(scrollbar(10, 100, 45)); h != 10 {
		t.Errorf("height = %d", h)
	}
}

func TestLogsViewWithScrollbarKeepsSize(t *testing.T) {
	cols := []table.Column{{Title: "C", Width: 10}, {Title: "", Width: 25}}
	m := model{
		containersTable: table.New(table.WithColumns(cols), table.WithFocused(true)),
		imageTable:      table.New(table.WithColumns(cols)),
		containerTab:    containerLogsTab,
		logsViewport:    viewport.New(10, 10),
	}
	m.resize(120, 40)
	m.logsViewport.SetContent(strings.Repeat("line\n", 500))
	m.logsViewport.GotoBottom()
	out := m.View()
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size = %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
	if !strings.Contains(out, "█") {
		t.Error("scrollbar thumb not rendered")
	}
}

func newTestModel() model {
	cols := []table.Column{{Title: "C", Width: 10}, {Title: "", Width: 25}}
	m := model{
		containersTable: table.New(table.WithColumns(cols), table.WithFocused(true)),
		imageTable:      table.New(table.WithColumns(cols)),
		containerTab:    containerInfoTab,
		logsViewport:    viewport.New(10, 10),
	}
	m.resize(120, 40)
	return m
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
}

func TestClickFocusesPane(t *testing.T) {
	m := newTestModel()
	leftW, _, topH, _ := m.layout()
	cases := []struct {
		name string
		x, y int
		want pane
	}{
		{"images", 5, topH + 2, paneImages},
		{"info", leftW + 5, 5, paneInfo},
		{"containers", 5, 2, paneContainers},
	}
	for _, c := range cases {
		next, _ := m.Update(click(c.x, c.y))
		m = next.(model)
		if m.focus != c.want {
			t.Errorf("%s: focus = %d, want %d", c.name, m.focus, c.want)
		}
		if got := m.containersTable.Focused(); got != (c.want == paneContainers) {
			t.Errorf("%s: containers focused = %v", c.name, got)
		}
		if got := m.imageTable.Focused(); got != (c.want == paneImages) {
			t.Errorf("%s: images focused = %v", c.name, got)
		}
	}
	// moving the focus never changes what the details panel shows
	m.focusPane(paneImages)
	m.focusPane(paneInfo)
	if m.source != paneContainers {
		t.Errorf("source = %d, want containers (unchanged)", m.source)
	}
	// click outside the terminal is ignored
	next, _ := m.Update(click(500, 500))
	if next.(model).focus != paneInfo {
		t.Error("click outside changed focus")
	}
}

func TestTabCyclesThreePanes(t *testing.T) {
	m := newTestModel()
	want := []pane{paneImages, paneInfo, paneContainers}
	for _, w := range want {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
		m = next.(model)
		if m.focus != w {
			t.Fatalf("focus = %d, want %d", m.focus, w)
		}
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if next.(model).focus != paneInfo {
		t.Error("shift+tab should go back to the info panel")
	}
}

func TestFocusedPaneHasDistinctBorder(t *testing.T) {
	if paneStyle(true).GetBorderStyle() == paneStyle(false).GetBorderStyle() {
		t.Fatal("focused and unfocused borders must differ")
	}
	m := newTestModel()
	for _, p := range []pane{paneContainers, paneImages, paneInfo} {
		m.focusPane(p)
		out := m.View()
		// exactly one panel is drawn with the thick border (3 corners... top-left one)
		if n := strings.Count(out, "┏"); n != 1 {
			t.Errorf("focus %d: %d thick panels, want 1", p, n)
		}
		if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
			t.Errorf("focus %d: size %dx%d", p, lipgloss.Width(out), lipgloss.Height(out))
		}
	}
}

func TestTabsCycleIncludesStats(t *testing.T) {
	m := newTestModel()
	seen := []string{}
	for i := 0; i < 3; i++ {
		m.cycleTab(1)
		seen = append(seen, m.containerTab)
	}
	if strings.Join(seen, ",") != "Logs,Stats,Info" {
		t.Errorf("tab order = %v", seen)
	}
	m.cycleTab(-1)
	if m.containerTab != containerStatsTab {
		t.Errorf("left from Info = %q, want Stats", m.containerTab)
	}
}

func TestParseStats(t *testing.T) {
	raw := `[{"blockReadBytes":302827520,"blockWriteBytes":311296,"cpuUsageUsec":29942191,"cpuUtilization":0.03,"id":"web","memoryLimitBytes":4294967296,"memoryUsageBytes":343715840,"networkRxBytes":18525,"networkTxBytes":5981,"numProcesses":52}]`
	s, err := container.ParseStats([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "web" || s.NumProcesses != 52 || s.MemoryLimitBytes != 4294967296 || s.NetworkRxBytes != 18525 {
		t.Errorf("unexpected stats: %+v", s)
	}
	if got := s.CPUPercent(); got < 2.99 || got > 3.01 {
		t.Errorf("CPUPercent = %f", got)
	}
	if _, err := container.ParseStats([]byte(`[]`)); err == nil {
		t.Error("empty list should fail")
	}
	if _, err := container.ParseStats([]byte(`nope`)); err == nil {
		t.Error("invalid JSON should fail")
	}
}

func TestStatsViewRendersAndKeepsSize(t *testing.T) {
	m := newTestModel()
	m.setContainers([]container.Container{{ID: "web", Name: "web", State: "running", Image: "img"}})
	m.containerTab = containerStatsTab

	if !strings.Contains(m.View(), "Loading stats") {
		t.Error("expected loading state")
	}
	next, _ := m.Update(statsMsg{id: "web", stats: container.Stats{
		ID: "web", CPUUtilization: 0.5, MemoryUsageBytes: 1 << 30, MemoryLimitBytes: 4 << 30, NumProcesses: 7,
	}})
	m = next.(model)
	out := m.View()
	for _, want := range []string{"CPU", "50.0%", "Memory", "25.0%", "1.0 GiB / 4.0 GiB", "Procs"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats view missing %q", want)
		}
	}
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}

	next, _ = m.Update(statsMsg{id: "web", err: errors.New("no such container")})
	if !strings.Contains(next.(model).View(), "Stats unavailable") {
		t.Error("expected error state")
	}
}

func TestStaleStatsTickIsIgnored(t *testing.T) {
	m := newTestModel()
	m.containerTab = containerStatsTab
	m.statsGen = 5
	if _, cmd := m.Update(statsTickMsg{gen: 4}); cmd != nil {
		t.Error("stale tick must stop its loop")
	}
	m.containerTab = containerInfoTab
	if _, cmd := m.Update(statsTickMsg{gen: 5}); cmd != nil {
		t.Error("tick must stop when stats tab is not visible")
	}
}

func TestFormatBytes(t *testing.T) {
	for in, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 343715840: "327.8 MiB", 4 << 30: "4.0 GiB"} {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestStatsRefetchOnSelectionChange(t *testing.T) {
	m := newTestModel()
	m.setContainers([]container.Container{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}})
	m.containerTab = containerStatsTab
	gen := m.statsGen
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if cmd == nil || next.(model).statsGen == gen {
		t.Error("moving the selection on the stats tab should restart the stats loop")
	}
}

func TestTabBarVisibleOnEveryFocus(t *testing.T) {
	m := newTestModel()
	for _, p := range []pane{paneContainers, paneImages, paneInfo, paneImages} {
		m.focusPane(p)
		out := m.View()
		for _, tab := range containerTabs {
			if !strings.Contains(out, tab) {
				t.Errorf("focus %d: tab %q missing", p, tab)
			}
		}
	}
	// pressing tab from a fresh start must not hide the tabs
	m = newTestModel()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !strings.Contains(next.(model).View(), containerStatsTab) {
		t.Error("tabs disappeared after pressing tab")
	}
}

func TestEnterOnContainerMovesFocusToDetails(t *testing.T) {
	m := newTestModel()
	m.setContainers([]container.Container{{ID: "web", Name: "web", State: "running", Image: "img"}})
	m.containerTab = containerStatsTab

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(model)
	if m.focus != paneInfo || m.source != paneContainers {
		t.Fatalf("focus=%d source=%d, want details focused showing a container", m.focus, m.source)
	}
	if m.containersTable.Focused() {
		t.Error("containers table should be blurred")
	}
	if cmd == nil {
		t.Error("stats tab should start sampling on enter")
	}

	// from the details panel the tabs still switch
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if next.(model).containerTab != containerLogsTab {
		t.Errorf("left in details panel: tab = %q", next.(model).containerTab)
	}
}

func TestEnterOnImageKeepsFocusOnImages(t *testing.T) {
	m := newTestModel()
	m.focusPane(paneImages)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(model)
	if m.focus != paneImages {
		t.Errorf("focus = %d, want images (unchanged behavior)", m.focus)
	}
}

func statsModel() model {
	m := newTestModel()
	m.setContainers([]container.Container{{ID: "web", Name: "web", State: "running", Image: "img"}})
	m.containerTab = containerStatsTab
	m.source = paneContainers
	m.statsGen = 1
	return m
}

func TestStatsSurviveContainerRestart(t *testing.T) {
	m := statsModel()
	good := container.Stats{ID: "web", CPUUtilization: 0.5, MemoryUsageBytes: 1 << 30, MemoryLimitBytes: 4 << 30}

	next, cmd := m.Update(statsMsg{gen: 1, id: "web", stats: good})
	m = next.(model)
	if cmd == nil {
		t.Fatal("loop must schedule the next sample")
	}

	// container restarts: the CLI answers with no stats
	next, cmd = m.Update(statsMsg{gen: 1, id: "web", err: container.ErrNotRunning})
	m = next.(model)
	if cmd == nil {
		t.Fatal("loop must keep polling while the container is down")
	}
	out := m.View()
	if !strings.Contains(out, "50.0%") || !strings.Contains(out, "waiting for it") {
		t.Errorf("last sample / notice not shown while restarting:\n%s", out)
	}

	// it comes back: fresh numbers replace the notice
	next, _ = m.Update(statsMsg{gen: 1, id: "web", stats: container.Stats{ID: "web", CPUUtilization: 0.1, MemoryLimitBytes: 4 << 30}})
	out = next.(model).View()
	if !strings.Contains(out, "10.0%") || strings.Contains(out, "waiting for it") {
		t.Error("stats did not recover after restart")
	}
}

func TestStatsNeverShowOtherContainersNumbers(t *testing.T) {
	m := statsModel()
	m.stats, m.statsID, m.hasStats = container.Stats{CPUUtilization: 0.9, MemoryLimitBytes: 1}, "other", true
	next, _ := m.Update(statsMsg{gen: 1, id: "web", err: container.ErrNotRunning})
	out := next.(model).View()
	if strings.Contains(out, "90.0%") {
		t.Error("showing another container's last sample")
	}
}

func TestStatsLoopStopsWhenTabHidden(t *testing.T) {
	m := statsModel()
	m.containerTab = containerInfoTab
	if _, cmd := m.Update(statsMsg{gen: 1, id: "web", stats: container.Stats{}}); cmd != nil {
		t.Error("no new sample when the stats tab is not visible")
	}
	if _, cmd := m.Update(statsMsg{gen: 0, id: "web"}); cmd != nil {
		t.Error("answer of a replaced loop must be ignored")
	}
}

func TestParseStatsEmptyMeansNotRunning(t *testing.T) {
	if _, err := container.ParseStats([]byte(`[]`)); !errors.Is(err, container.ErrNotRunning) {
		t.Errorf("err = %v, want ErrNotRunning", err)
	}
}

func sampleContainers() []container.Container {
	return []container.Container{
		{ID: "valkey.deploy", Name: "valkey", Service: "valkey", Project: "deploy", State: "running"},
		{ID: "buildkit", Name: "buildkit", State: "running"},
		{ID: "billing-api.deploy", Name: "billing-api", Service: "billing-api", Project: "deploy", State: "stopped"},
		{ID: "platform_postgres", Name: "postgres", Service: "postgres", Project: "web", State: "running"},
	}
}

func TestBuildRowsGroupsByProject(t *testing.T) {
	rows, tableRows := buildRows(sampleContainers())
	var titles []string
	for _, r := range tableRows {
		titles = append(titles, strings.TrimSpace(r[0]))
	}
	want := []string{
		"▾ deploy", "○ billing-api", "● valkey", // sorted by service name
		"▾ web", "● postgres",
		"▾ standalone", "● buildkit", // non-compose containers last
	}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Errorf("rows = %v\nwant  %v", titles, want)
	}
	if got := tableRows[0][1]; got != "1/2 up" {
		t.Errorf("deploy summary = %q, want 1/2 up", got)
	}
	if len(rows) != len(tableRows) {
		t.Fatalf("rows/tableRows mismatch: %d vs %d", len(rows), len(tableRows))
	}
	for i, r := range rows {
		if r.header != strings.HasPrefix(tableRows[i][0], "▾") {
			t.Errorf("row %d header flag mismatch", i)
		}
	}
}

func TestBuildRowsWithoutComposeHasOneGroup(t *testing.T) {
	_, tableRows := buildRows([]container.Container{{ID: "a", Name: "a", State: "running"}})
	if len(tableRows) != 2 || !strings.Contains(tableRows[0][0], "standalone") {
		t.Errorf("rows = %v", tableRows)
	}
	if rows, tr := buildRows(nil); len(rows) != 0 || len(tr) != 0 {
		t.Error("no containers must give no rows")
	}
}

func TestCursorSkipsProjectHeaders(t *testing.T) {
	m := newTestModel()
	m.setContainers(sampleContainers())
	if c, ok := m.selectedContainer(); !ok || c.Name != "billing-api" {
		t.Fatalf("initial selection = %+v ok=%v, want first container", c, ok)
	}
	var seen []string
	for i := 0; i < 6; i++ {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = next.(model)
		c, ok := m.selectedContainer()
		if !ok {
			t.Fatalf("step %d: cursor stopped on a header (row %d)", i, m.containersTable.Cursor())
		}
		seen = append(seen, c.Name)
	}
	if strings.Join(seen, ",") != "valkey,postgres,buildkit,buildkit,buildkit,buildkit" {
		t.Errorf("down sequence = %v", seen)
	}
	for i := 0; i < 8; i++ {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyUp})
		m = next.(model)
		if _, ok := m.selectedContainer(); !ok {
			t.Fatalf("up step %d: cursor on a header", i)
		}
	}
	if c, _ := m.selectedContainer(); c.Name != "billing-api" {
		t.Errorf("after going up, selected %q, want billing-api", c.Name)
	}
}

func TestSetContainersKeepsSelectionByID(t *testing.T) {
	m := newTestModel()
	m.setContainers(sampleContainers())
	m.containersTable.SetCursor(2) // valkey
	if c, _ := m.selectedContainer(); c.ID != "valkey.deploy" {
		t.Fatalf("setup: selected %q", c.ID)
	}
	// a new container appears before it: selection must follow valkey
	more := append(sampleContainers(), container.Container{ID: "a.deploy", Name: "a", Project: "deploy", Service: "a", State: "running"})
	m.setContainers(more)
	if c, _ := m.selectedContainer(); c.ID != "valkey.deploy" {
		t.Errorf("selection moved to %q after refresh", c.ID)
	}
	// selected container disappears: falls back to a container, never a header
	m.setContainers([]container.Container{{ID: "x", Name: "x", State: "running"}})
	if c, ok := m.selectedContainer(); !ok || c.ID != "x" {
		t.Errorf("fallback selection = %+v ok=%v", c, ok)
	}
	m.setContainers(nil)
	if _, ok := m.selectedContainer(); ok {
		t.Error("empty list must have no selection")
	}
}

func TestViewShowsServiceNamesAndProjects(t *testing.T) {
	m := newTestModel()
	m.setContainers(sampleContainers())
	out := m.View()
	for _, want := range []string{"deploy", "billing-api", "valkey", "web", "standalone", "buildkit", "1/2 up"} {
		if !strings.Contains(out, want) {
			t.Errorf("view missing %q", want)
		}
	}
	if strings.Contains(out, "valkey.deploy") {
		t.Error("compose containers should show the service name, not the full ID")
	}
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
}

func TestActionsOnHeaderDoNothing(t *testing.T) {
	m := newTestModel()
	m.setContainers(sampleContainers())
	m.containersTable.SetCursor(0) // header
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStop)})
	if cmd != nil || next.(model).infoBox != "No container selected" {
		t.Errorf("stop on header: cmd=%v info=%q", cmd != nil, next.(model).infoBox)
	}
}

func TestParseListComposeLabels(t *testing.T) {
	raw := `[
	 {"status":{"state":"running"},"configuration":{"id":"valkey.deploy","image":{"reference":"docker.io/valkey/valkey:8"},"labels":{"com.docker.compose.project":"deploy","com.docker.compose.service":"valkey"}}},
	 {"status":{"state":"stopped"},"configuration":{"id":"plain","image":{"reference":"alpine"},"labels":{}}},
	 {"status":{"state":"running"},"configuration":{"id":"half","image":{"reference":"x"},"labels":{"com.docker.compose.service":"svc"}}},
	 {"status":{"state":"running"},"configuration":{"id":"builder","image":{"reference":"b"},"labels":{"com.apple.container.plugin":"builder"}}}
	]`
	cs, err := container.ParseList([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 4 {
		t.Fatalf("len = %d", len(cs))
	}
	if c := cs[0]; c.Name != "valkey" || c.Project != "deploy" || c.Service != "valkey" || c.State != "running" || c.Image != "docker.io/valkey/valkey:8" || c.ID != "valkey.deploy" {
		t.Errorf("compose container = %+v", c)
	}
	if c := cs[1]; c.Name != "plain" || c.Project != "" || c.State != "stopped" {
		t.Errorf("plain container = %+v", c)
	}
	if c := cs[2]; c.Name != "half" || c.Project != "" || c.Service != "" {
		t.Errorf("service label without project must not group: %+v", c)
	}
	if c := cs[3]; c.Name != "builder" || c.Project != "" {
		t.Errorf("builder = %+v", c)
	}
	if cs, err := container.ParseList([]byte(`[]`)); err != nil || len(cs) != 0 {
		t.Errorf("empty list: %v %v", cs, err)
	}
	if _, err := container.ParseList([]byte(`nope`)); err == nil {
		t.Error("invalid JSON must fail")
	}
}
