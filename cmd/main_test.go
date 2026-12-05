package main

import (
	"context"
	"errors"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	container "lazycontainer/pkg/container"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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
	m.appendLogs(strings.Split(strings.Repeat("line\n", 500), "\n"))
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
	rows, tableRows := buildRows(sampleContainers(), nil)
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
	_, tableRows := buildRows([]container.Container{{ID: "a", Name: "a", State: "running"}}, nil)
	if len(tableRows) != 2 || !strings.Contains(tableRows[0][0], "standalone") {
		t.Errorf("rows = %v", tableRows)
	}
	if rows, tr := buildRows(nil, nil); len(rows) != 0 || len(tr) != 0 {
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

func rowFor(m model, name string) (string, bool) {
	for _, r := range m.containersTable.Rows() {
		if strings.Contains(r[0], name) {
			return r[1], true
		}
	}
	return "", false
}

func runningModel() model {
	m := newTestModel()
	m.setContainers(sampleContainers())
	// select valkey
	for i, r := range m.rows {
		if !r.header && m.containers[r.idx].Name == "valkey" {
			m.containersTable.SetCursor(i)
		}
	}
	return m
}

func TestActionKeysShowTransientStateAndClearOnDone(t *testing.T) {
	cases := []struct{ key, want string }{
		{keyStop, "stopping"},
		{keyStart, "starting"},
		{keyRestart, "restarting"},
	}
	for _, c := range cases {
		m := runningModel()
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(c.key)})
		m = next.(model)
		if cmd == nil {
			t.Fatalf("%s: no command", c.key)
		}
		if got, _ := rowFor(m, "valkey"); got != c.want {
			t.Errorf("%s: state = %q, want %q immediately", c.key, got, c.want)
		}
		if !strings.Contains(m.View(), c.want) {
			t.Errorf("%s: %q not rendered", c.key, c.want)
		}

		// action finished: no flash of the old cached state, a refresh is requested
		gen := m.listGen
		next, cmd = m.Update(actionDoneMsg{label: "x", id: "valkey.deploy"})
		m = next.(model)
		if got, _ := rowFor(m, "valkey"); got != c.want {
			t.Errorf("%s: state after done = %q, want %q until the fresh list arrives", c.key, got, c.want)
		}
		if cmd == nil || m.listGen != gen+1 {
			t.Errorf("%s: done must request a fresh list (gen %d -> %d)", c.key, gen, m.listGen)
		}

		// the fresh list arrives: real state replaces the transient one
		fresh := sampleContainers()
		fresh[0].State = "stopped"
		next, cmd = m.Update(listMsg{gen: m.listGen, containers: fresh})
		m = next.(model)
		if got, _ := rowFor(m, "valkey"); got != "stopped" {
			t.Errorf("%s: state after fresh list = %q, want stopped", c.key, got)
		}
		if cmd == nil || len(m.pending) != 0 || len(m.settling) != 0 {
			t.Errorf("%s: pending=%v settling=%v cmd=%v", c.key, m.pending, m.settling, cmd != nil)
		}
	}
}

func TestPendingStateWinsOverPollingWhileActionRuns(t *testing.T) {
	m := runningModel()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyRestart)})
	m = next.(model)

	// the CLI reports "stopped" in the middle of a restart: still "restarting"
	mid := sampleContainers()
	mid[0].State = "stopped"
	next, cmd := m.Update(listMsg{gen: m.listGen, containers: mid})
	m = next.(model)
	if got, _ := rowFor(m, "valkey"); got != "restarting" {
		t.Errorf("state mid-restart = %q, want restarting", got)
	}
	if cmd == nil {
		t.Error("polling must continue")
	}
}

func TestPollingUpdatesStatesChangedOutsideTheApp(t *testing.T) {
	m := runningModel()
	if got, _ := rowFor(m, "billing-api"); got != "stopped" {
		t.Fatalf("setup: %q", got)
	}
	cs := sampleContainers()
	cs[2].State = "running" // someone ran `container start` elsewhere
	next, cmd := m.Update(listMsg{gen: m.listGen, containers: cs})
	m = next.(model)
	if got, _ := rowFor(m, "billing-api"); got != "running" {
		t.Errorf("state = %q, want running", got)
	}
	if hdr, _ := rowFor(m, "deploy"); hdr != "2/2 up" {
		t.Errorf("header summary = %q, want 2/2 up", hdr)
	}
	if cmd == nil {
		t.Error("loop must schedule the next refresh")
	}
	// and a new container appears
	cs = append(cs, container.Container{ID: "new", Name: "new", State: "running"})
	next, _ = m.Update(listMsg{gen: m.listGen, containers: cs})
	if _, ok := rowFor(next.(model), "new"); !ok {
		t.Error("new container not listed")
	}
}

func TestStaleListAnswerIsIgnored(t *testing.T) {
	m := runningModel()
	m.listGen = 3
	old := sampleContainers()
	old[0].State = "exited"
	next, cmd := m.Update(listMsg{gen: 2, containers: old})
	if cmd != nil {
		t.Error("stale answer must not restart the loop (the fresh one does)")
	}
	if got, _ := rowFor(next.(model), "valkey"); got != "running" {
		t.Errorf("stale answer applied: %q", got)
	}
}

func TestListErrorKeepsLastListAndRetries(t *testing.T) {
	m := runningModel()
	next, cmd := m.Update(listMsg{gen: m.listGen, err: errors.New("daemon down")})
	m = next.(model)
	if cmd == nil {
		t.Error("must retry on the next tick")
	}
	if _, ok := rowFor(m, "valkey"); !ok || len(m.containers) != 4 {
		t.Error("last known list was lost on error")
	}
}

func TestPollingKeepsSelectionAndSkipsRedrawWhenUnchanged(t *testing.T) {
	m := runningModel()
	cur := m.containersTable.Cursor()
	m.setContainers(sampleContainers())
	if m.containersTable.Cursor() != cur {
		t.Error("cursor moved on an identical refresh")
	}
	before := m.shownRows
	m.setContainers(sampleContainers())
	if &before[0] != &m.shownRows[0] {
		t.Error("identical refresh rebuilt the table rows")
	}
}

func TestOneActionAtATimePerContainer(t *testing.T) {
	m := runningModel()
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStop)})
	m = next.(model)
	if cmd == nil {
		t.Fatal("first action should run")
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyRestart)})
	if cmd != nil {
		t.Error("a second action on the same container must be ignored while one runs")
	}
}

func TestInitStartsListPolling(t *testing.T) {
	if newTestModel().Init() == nil {
		t.Error("Init must start the list refresh loop")
	}
}

func TestOnlyOnePollingLoopSurvivesAnAction(t *testing.T) {
	m := runningModel()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStop)})
	m = next.(model)
	oldGen := m.listGen
	next, _ = m.Update(actionDoneMsg{label: "stop", id: "valkey.deploy"})
	m = next.(model)

	// a tick and an answer of the loop that was alive before the action
	if _, cmd := m.Update(listTickMsg{gen: oldGen}); cmd != nil {
		t.Error("old tick must die")
	}
	if _, cmd := m.Update(listMsg{gen: oldGen, containers: sampleContainers()}); cmd != nil {
		t.Error("old answer must die")
	}
	// the new loop continues
	if _, cmd := m.Update(listTickMsg{gen: m.listGen}); cmd == nil {
		t.Error("current tick must fetch")
	}
}

func TestFailedActionAlsoSettles(t *testing.T) {
	m := runningModel()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStop)})
	m = next.(model)
	next, _ = m.Update(actionDoneMsg{label: "stop", id: "valkey.deploy", err: errors.New("boom")})
	m = next.(model)
	if !strings.Contains(m.infoBox, "Failed to stop") {
		t.Errorf("infoBox = %q", m.infoBox)
	}
	next, _ = m.Update(listMsg{gen: m.listGen, containers: sampleContainers()})
	m = next.(model)
	if got, _ := rowFor(m, "valkey"); got != "running" {
		t.Errorf("after a failed stop the real state (running) must return, got %q", got)
	}
	// a new action is allowed again
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStop)}); cmd == nil {
		t.Error("new action should be accepted after the previous one settled")
	}
}

// fakeFollow is a controllable stand-in for container.FollowLogs.
type fakeFollow struct {
	mu      sync.Mutex
	opened  []string
	lines   chan string
	cancels int
}

func newFakeFollow() *fakeFollow { return &fakeFollow{lines: make(chan string, 4096)} }

func (f *fakeFollow) follow(ctx context.Context, id string, tail int, send func(string)) error {
	f.mu.Lock()
	f.opened = append(f.opened, id)
	f.mu.Unlock()
	for {
		select {
		case l := <-f.lines:
			send(l)
		case <-ctx.Done():
			f.mu.Lock()
			f.cancels++
			f.mu.Unlock()
			return nil
		}
	}
}

func (f *fakeFollow) openCount() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.opened) }
func (f *fakeFollow) cancelCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancels
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func logsModel(f *fakeFollow) model {
	m := newTestModel()
	m.follow = f.follow
	m.setContainers(sampleContainers())
	m.containerTab = containerLogsTab
	m.source = paneContainers
	return m
}

// runCmd executes a command (or a batch) and returns the messages it produced,
// without waiting for commands that block longer than d.
func runCmd(c tea.Cmd, d time.Duration) []tea.Msg {
	if c == nil {
		return nil
	}
	out := make(chan tea.Msg, 8)
	go func() { out <- c() }()
	select {
	case msg := <-out:
		if b, ok := msg.(tea.BatchMsg); ok {
			var all []tea.Msg
			for _, sub := range b {
				all = append(all, runCmd(sub, d)...)
			}
			return all
		}
		return []tea.Msg{msg}
	case <-time.After(d):
		return nil
	}
}

func TestLogsStreamOpensOnlyWhileLogsTabIsVisible(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)

	// logs tab visible: stream opens for the selected container
	cmd := m.syncLogs()
	if cmd == nil || m.stream == nil || m.stream.id != "billing-api.deploy" {
		t.Fatalf("stream = %+v", m.stream)
	}
	runCmd(cmd, 50*time.Millisecond)
	waitFor(t, "follow to open", func() bool { return f.openCount() == 1 })

	// same container, same run: no new stream
	if c := m.syncLogs(); c != nil {
		t.Error("must not reopen the same stream")
	}

	// leaving the tab closes it
	m.containerTab = containerInfoTab
	m.syncLogs()
	if m.stream != nil {
		t.Error("stream must close when the logs tab is hidden")
	}
	waitFor(t, "cancel", func() bool { return f.cancelCount() == 1 })
}

func TestLogsStreamFollowsSelectionAndRestart(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	runCmd(m.syncLogs(), 50*time.Millisecond)
	first := m.stream
	m.logLines = []string{"old line"}

	// another container selected: old stream closed, panel cleared
	m.containersTable.SetCursor(2)
	cmd := m.syncLogs()
	if cmd == nil || m.stream == first || m.stream.id != "valkey.deploy" {
		t.Fatalf("stream should move to valkey, got %+v", m.stream)
	}
	if len(m.logLines) != 0 {
		t.Error("panel must be cleared for a different container")
	}
	runCmd(cmd, 50*time.Millisecond)

	// the container restarts (StartedAt changes): fresh stream, panel cleared
	cs := sampleContainers()
	for i := range cs {
		if cs[i].ID == "valkey.deploy" {
			cs[i].StartedAt = "2026-12-05T22:00:00Z"
		}
	}
	m.logLines = []string{"before restart"}
	m.setContainers(cs)
	before := m.stream
	if c := m.syncLogs(); c == nil || m.stream == before || len(m.logLines) != 0 {
		t.Errorf("restart must reopen the stream and clear the panel (stream same=%v lines=%d)", m.stream == before, len(m.logLines))
	}
}

func TestLogChunksAppendBatchAndTrim(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	cmd := m.syncLogs()
	gen := m.stream.gen

	for i := 0; i < 5; i++ {
		f.lines <- "line"
	}
	msgs := runCmd(cmd, 2*time.Second)
	if len(msgs) != 1 {
		t.Fatalf("msgs = %d", len(msgs))
	}
	chunk, ok := msgs[0].(logChunkMsg)
	if !ok || chunk.gen != gen || len(chunk.lines) != 5 {
		t.Fatalf("5 quick lines must arrive as one chunk, got %+v", msgs[0])
	}

	next, again := m.Update(chunk)
	m = next.(model)
	if len(m.logLines) != 5 || again == nil {
		t.Errorf("lines=%d next wait=%v", len(m.logLines), again != nil)
	}

	// the buffer never grows past LogTailLines
	big := make([]string, container.LogTailLines+50)
	for i := range big {
		big[i] = fmt.Sprintf("n%d", i)
	}
	m.appendLogs(big)
	if len(m.logLines) != container.LogTailLines || m.logLines[len(m.logLines)-1] != fmt.Sprintf("n%d", len(big)-1) {
		t.Errorf("trim failed: %d lines", len(m.logLines))
	}
}

func TestLogsAutoFollowOnlyAtBottom(t *testing.T) {
	m := newTestModel()
	m.resize(120, 30)
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("l%d", i)
	}
	m.appendLogs(lines)
	if !m.logsViewport.AtBottom() {
		t.Fatal("first load must start at the latest line")
	}
	m.appendLogs([]string{"new"})
	if !m.logsViewport.AtBottom() {
		t.Error("at the bottom: must keep following")
	}

	m.logsViewport.SetYOffset(10)
	m.appendLogs([]string{"newer", "newest"})
	if m.logsViewport.AtBottom() || m.logsViewport.YOffset != 10 {
		t.Errorf("scrolled up: position must not move (offset %d)", m.logsViewport.YOffset)
	}

	m.logsViewport.GotoBottom()
	m.appendLogs([]string{"again"})
	if !m.logsViewport.AtBottom() {
		t.Error("back at the bottom: following must resume")
	}
}

func TestStaleLogChunksAreIgnored(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	oldGen := m.stream.gen
	m.containerTab = containerInfoTab
	m.syncLogs() // closes: logGen moves on

	next, cmd := m.Update(logChunkMsg{gen: oldGen, lines: []string{"ghost"}})
	if cmd != nil || len(next.(model).logLines) != 0 {
		t.Error("a chunk of a closed stream must be dropped")
	}
}

func TestLogStreamEndShowsNoticeAndKeepsLines(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	next, _ := m.Update(logChunkMsg{gen: m.stream.gen, lines: []string{"hello"}, done: true, err: errors.New("daemon gone")})
	m = next.(model)
	out := m.View()
	if !strings.Contains(out, "hello") || !strings.Contains(out, "daemon gone") {
		t.Errorf("lines and end notice must stay visible:\n%s", out)
	}
	// no hot loop: nothing is scheduled after the end
	if _, cmd := m.Update(logChunkMsg{gen: m.stream.gen, done: true}); cmd != nil {
		t.Error("an ended stream must not schedule more reads")
	}
}

func TestLogsEmptyStateAndSize(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	out := m.View()
	if !strings.Contains(out, "Waiting for logs") {
		t.Error("empty logs must say they are waiting")
	}
	m.appendLogs([]string{strings.Repeat("a very long line ", 40), "short"})
	out = m.View()
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
}

func TestQuitClosesLogStream(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	waitFor(t, "open", func() bool { return f.openCount() == 1 })
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	waitFor(t, "cancel on quit", func() bool { return f.cancelCount() == 1 })
}

func TestEnterOnLogsTabReloadsStream(t *testing.T) {
	f := newFakeFollow()
	m := logsModel(f)
	m.focusPane(paneContainers)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	first := m.stream
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(model)
	if m.stream == first || m.stream == nil || cmd == nil {
		t.Error("enter on the logs tab must reload the stream")
	}
}

func TestLogsNotStartedWithoutFollowFunc(t *testing.T) {
	m := logsModel(newFakeFollow())
	m.follow = nil
	if m.syncLogs() != nil || m.stream != nil {
		t.Error("no follow func: nothing must start")
	}
}

// --- wrapped logs and selection ---

func motion(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion}
}

func release(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonNone, Action: tea.MouseActionRelease}
}

// copyModel is a logs model whose clipboard records what it receives.
func copyModel(copied *[]string) model {
	m := newTestModel()
	m.containerTab = containerLogsTab
	m.source = paneContainers
	m.setContainers(sampleContainers())
	m.copy = func(s string) error { *copied = append(*copied, s); return nil }
	return m
}

func send(m model, msgs ...tea.Msg) (model, []tea.Cmd) {
	var cmds []tea.Cmd
	for _, msg := range msgs {
		next, cmd := m.update(msg)
		m = next.(model)
		cmds = append(cmds, cmd)
	}
	return m, cmds
}

// finish runs the commands and feeds their messages back to the model.
func finish(m model, cmds []tea.Cmd) model {
	for _, c := range cmds {
		for _, msg := range runCmd(c, 200*time.Millisecond) {
			if _, ok := msg.(logCopiedMsg); ok {
				next, _ := m.update(msg)
				m = next.(model)
			}
		}
	}
	return m
}

func TestLongLineWrapsAndKeepsEveryCharacter(t *testing.T) {
	m := newTestModel()
	m.containerTab = containerLogsTab
	m.source = paneContainers
	long := strings.Repeat("0123456789", 30) // 300 chars, viewport is 73 wide
	m.appendLogs([]string{long})
	if got := len(m.logRows); got != 5 {
		t.Fatalf("rows = %d, want 5", got)
	}
	var joined string
	for _, r := range m.logRows {
		joined += r.plain
	}
	if joined != long {
		t.Error("wrapping lost or changed characters")
	}
	out := m.View()
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
	if !strings.Contains(out, long[len(long)-10:]) {
		t.Error("the end of the long line is not on screen")
	}
}

func TestWrapRowsHandlesWideCharsAndANSI(t *testing.T) {
	rows := wrapRows(strings.Repeat("日", 10), 5)
	if len(rows) != 5 || rows[0].width != 4 {
		t.Errorf("wide chars: %d rows, first width %d", len(rows), rows[0].width)
	}
	rows = wrapRows("\x1b[31m"+strings.Repeat("a", 12)+"\x1b[0m", 5)
	if len(rows) != 3 || rows[0].plain != "aaaaa" {
		t.Errorf("ansi: %d rows, first %q", len(rows), rows[0].plain)
	}
	if rows := wrapRows("", 5); len(rows) != 1 {
		t.Errorf("empty line must be one row, got %d", len(rows))
	}
}

func TestScrollbarCountsWrappedRows(t *testing.T) {
	m := newTestModel()
	m.containerTab = containerLogsTab
	m.source = paneContainers
	m.appendLogs([]string{"a short line"}) // fits: full thumb
	if m.logsViewport.TotalLineCount() != 1 {
		t.Fatalf("total = %d", m.logsViewport.TotalLineCount())
	}
	m.appendLogs([]string{strings.Repeat("x", 73*60)}) // 60 rows
	if got := m.logsViewport.TotalLineCount(); got != 61 {
		t.Errorf("total = %d, want 61 wrapped rows", got)
	}
}

func TestWrappedAppendFollowsBottomAndKeepsScrolledPosition(t *testing.T) {
	m := newTestModel()
	lines := make([]string, 50)
	for i := range lines {
		lines[i] = fmt.Sprintf("l%d %s", i, strings.Repeat("y", 150)) // 3 rows each
	}
	m.appendLogs(lines)
	if !m.logsViewport.AtBottom() {
		t.Fatal("must start at the bottom")
	}
	m.appendLogs([]string{strings.Repeat("z", 400)})
	if !m.logsViewport.AtBottom() {
		t.Error("at the bottom: wrapped append must keep following")
	}
	m.logsViewport.SetYOffset(20)
	top := m.logRows[20].plain
	m.appendLogs([]string{strings.Repeat("w", 400)})
	if m.logsViewport.YOffset != 20 || m.logRows[20].plain != top {
		t.Errorf("scrolled up: offset moved to %d", m.logsViewport.YOffset)
	}
}

func TestTrimKeepsScrolledTextWithWrapping(t *testing.T) {
	m := newTestModel()
	big := make([]string, container.LogTailLines)
	for i := range big {
		big[i] = fmt.Sprintf("n%d %s", i, strings.Repeat("q", 100)) // 2 rows
	}
	m.appendLogs(big)
	m.logsViewport.SetYOffset(600)
	row := m.logRows[600]
	want := fmt.Sprintf("n%d ", row.line)
	m.appendLogs([]string{"a", "b", "c"})
	got := m.logRows[m.logsViewport.YOffset]
	if !strings.HasPrefix(got.plain, want) || got.sub != row.sub {
		t.Errorf("visible top changed: %q (was %q)", got.plain[:6], want)
	}
}

func TestResizeRewrapsAndKeepsTopLine(t *testing.T) {
	m := newTestModel()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = fmt.Sprintf("L%03d %s", i, strings.Repeat("r", 120))
	}
	m.appendLogs(lines)
	m.logsViewport.SetYOffset(50)
	topLine := m.logRows[50].line
	before := len(m.logRows)
	m.resize(200, 40)
	if len(m.logRows) >= before {
		t.Errorf("wider panel must need fewer rows: %d -> %d", before, len(m.logRows))
	}
	if got := m.logRows[m.logsViewport.YOffset].line; got != topLine {
		t.Errorf("top line %d, want %d", got, topLine)
	}
	if m.logsViewport.TotalLineCount() != len(m.logRows) {
		t.Error("viewport and rows out of sync")
	}
	out := m.View()
	if lipgloss.Height(out) != 40 || lipgloss.Width(out) != 200 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
}

func TestLogsOriginMatchesScreen(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"MARKER-first-line"})
	x, y := m.logOrigin()
	lines := strings.Split(m.View(), "\n")
	got := []rune(ansi.Strip(lines[y]))
	if rest := string(got[x:]); !strings.HasPrefix(rest, "MARKER-first-line") {
		t.Errorf("row %d does not start with the log text at column %d: %q", y, x, string(got))
	}
}

func TestDragCopiesExactText(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"hello world", "second line   ", "third"})
	x0, y0 := m.logOrigin()
	// the 3 lines sit at the bottom of the viewport only if they fill it; they do not
	m, cmds := send(m, click(x0+6, y0), motion(x0+8, y0+1), release(x0+3, y0+2))
	m = finish(m, cmds)
	want := "world\nsecond line\nthir"
	if len(copied) != 1 || copied[0] != want {
		t.Fatalf("copied %q, want %q", copied, want)
	}
	if !strings.Contains(m.View(), "Copied 3 lines") {
		t.Error("notice missing")
	}
}

func TestDragBackwardsCopiesSameText(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"abcdefghij"})
	x0, y0 := m.logOrigin()
	m, cmds := send(m, click(x0+7, y0), motion(x0+2, y0), release(x0+2, y0))
	finish(m, cmds)
	if len(copied) != 1 || copied[0] != "cdefgh" {
		t.Errorf("copied %q", copied)
	}
}

func TestWrappedContinuationJoinsWithoutNewline(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	long := strings.Repeat("abcdefghij", 10) // 100 chars: rows of 73 + 27
	m.appendLogs([]string{long, "next"})
	x0, y0 := m.logOrigin()
	m, cmds := send(m, click(x0+70, y0), motion(x0+4, y0+1), release(x0+4, y0+1))
	finish(m, cmds)
	want := long[70:78]
	if len(copied) != 1 || copied[0] != want {
		t.Errorf("copied %q, want %q", copied, want)
	}
	// across a real line break the newline is kept
	copied = nil
	m, cmds = send(m, click(x0+20, y0+1), motion(x0+1, y0+2), release(x0+1, y0+2))
	finish(m, cmds)
	if len(copied) != 1 || copied[0] != long[73+20:]+"\nne" {
		t.Errorf("copied %q", copied)
	}
}

func TestClickWithoutDragCopiesNothingAndClears(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"hello world"})
	x0, y0 := m.logOrigin()
	m, cmds := send(m, click(x0, y0), motion(x0+4, y0), release(x0+4, y0))
	m = finish(m, cmds)
	if !m.logSel {
		t.Fatal("drag must leave a selection")
	}
	copied = nil
	m, cmds = send(m, click(x0+2, y0), release(x0+2, y0))
	m = finish(m, cmds)
	if m.logSel || len(copied) != 0 {
		t.Errorf("click: sel=%v copied=%q", m.logSel, copied)
	}
	if m.focus != paneInfo {
		t.Error("click must still focus the details pane")
	}
}

func TestSelectionIsHighlightedInView(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"hello world"})
	m.focusPane(paneInfo)
	plain := m.View()
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0), motion(x0+4, y0))
	got := m.logsView()
	if !strings.Contains(got, sgrReverse+"hello"+sgrNoReverse) {
		t.Errorf("highlight missing: %q", got)
	}
	if m.View() == plain {
		t.Error("view must differ with a selection")
	}
	if out := m.View(); lipgloss.Height(out) != 40 || lipgloss.Width(out) != 120 {
		t.Errorf("size %dx%d", lipgloss.Width(out), lipgloss.Height(out))
	}
	if a, b := ansi.Strip(m.View()), ansi.Strip(plain); a != b {
		t.Errorf("highlight must not change the text:\n%q\n%q", a, b)
	}
}

func TestSelectionStaysOnTextWhileLinesArriveAndScroll(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%03d", i)
	}
	m.appendLogs(lines)
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0+36), motion(x0+7, y0+36)) // last visible row: line-099
	m.appendLogs([]string{"newer", "newest"})             // viewport follows: text moves up
	m, _ = send(m, tea.MouseMsg{X: x0, Y: y0, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	m, cmds := send(m, release(x0+7, y0+36))
	_ = cmds
	r1, c1, r2, c2, ok := m.selRange()
	if !ok || selectionText(m.logRows, r1, c1, r2, c2) == "" {
		t.Fatal("selection lost")
	}
	if got := m.logRows[r1].plain; got != "line-099" {
		t.Errorf("selection moved to %q", got)
	}
}

func TestSelectionClearedOnResizeAndStreamReopen(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"hello world"})
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0), motion(x0+4, y0))
	if !m.logSel {
		t.Fatal("no selection")
	}
	m.resize(100, 30)
	if m.logSel {
		t.Error("resize must clear the selection")
	}

	f := newFakeFollow()
	m = logsModel(f)
	runCmd(m.syncLogs(), 20*time.Millisecond)
	m.copy = func(string) error { return nil }
	m.appendLogs([]string{"hello world"})
	x0, y0 = m.logOrigin()
	m, _ = send(m, click(x0, y0), motion(x0+4, y0))
	m.containersTable.SetCursor(2) // another container: stream reopens
	m.syncLogs()
	if m.logSel || m.logDrag {
		t.Error("stream reopen must clear the selection")
	}
}

func TestSelectionClearedWhenTrimmedAway(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	big := make([]string, container.LogTailLines)
	for i := range big {
		big[i] = fmt.Sprintf("n%d", i)
	}
	m.appendLogs(big)
	m.logsViewport.GotoTop()
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0), motion(x0+1, y0))
	m.appendLogs([]string{"a", "b"})
	if m.logSel {
		t.Error("selection of trimmed lines must be cleared")
	}
}

func TestDragOutsideAreaScrollsViewport(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%03d", i)
	}
	m.appendLogs(lines)
	m.logsViewport.SetYOffset(50)
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0+5), motion(x0+3, y0-1), motion(x0+3, y0-1))
	if m.logsViewport.YOffset != 48 {
		t.Errorf("offset = %d, want 48 (scrolled up while dragging above)", m.logsViewport.YOffset)
	}
	m, cmds := send(m, release(x0+3, y0-1))
	m = finish(m, cmds)
	if len(copied) != 1 || !strings.HasPrefix(copied[0], "line-048") {
		t.Errorf("copied %q", copied)
	}
}

func TestCopyErrorShowsNoticeAndEscClears(t *testing.T) {
	m := newTestModel()
	m.containerTab = containerLogsTab
	m.source = paneContainers
	m.setContainers(sampleContainers())
	m.copy = func(string) error { return errors.New("boom") }
	m.appendLogs([]string{"hello world"})
	x0, y0 := m.logOrigin()
	m, cmds := send(m, click(x0, y0), motion(x0+4, y0), release(x0+4, y0))
	m = finish(m, cmds)
	if !strings.Contains(m.View(), "Copy failed: boom") {
		t.Error("copy error must show as a notice")
	}
	m, _ = send(m, motion(x0, y0))
	m.logSel, m.logAnchor, m.logHead = true, logPos{0, 0, 0}, logPos{0, 0, 3}
	m, _ = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.logSel {
		t.Error("esc must clear the selection")
	}
}

func TestSelectionIgnoredOutsideLogsAndInOtherPanes(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	m.appendLogs([]string{"hello world"})
	m, cmds := send(m, click(5, 5), motion(8, 5), release(8, 5))
	m = finish(m, cmds)
	if m.logSel || len(copied) != 0 || m.focus != paneContainers {
		t.Errorf("left panes: sel=%v copied=%q focus=%d", m.logSel, copied, m.focus)
	}
	// info tab: no logs text, no selection
	m.containerTab = containerInfoTab
	x0, y0 := m.logOrigin()
	m, _ = send(m, click(x0, y0), motion(x0+4, y0))
	if m.logSel {
		t.Error("info tab must not select")
	}
}

func TestWheelStillScrollsLogs(t *testing.T) {
	var copied []string
	m := copyModel(&copied)
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = fmt.Sprintf("l%d", i)
	}
	m.appendLogs(lines)
	before := m.logsViewport.YOffset
	x0, y0 := m.logOrigin()
	m, _ = send(m, tea.MouseMsg{X: x0, Y: y0, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.logsViewport.YOffset >= before {
		t.Error("wheel up must scroll the logs up")
	}
}

func TestSelectionTextPure(t *testing.T) {
	rows := []logRow{
		{plain: "abcdef", width: 6, line: 0},
		{plain: "gh", width: 2, line: 0, sub: 1},
		{plain: "ij  ", width: 4, line: 1},
	}
	if got := selectionText(rows, 0, 2, 2, 3); got != "cdefgh\nij" {
		t.Errorf("got %q", got)
	}
	if got := selectionText(rows, 0, 1, 0, 2); got != "bc" {
		t.Errorf("got %q", got)
	}
}
