package main

import (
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
