package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// click handles a left press on the board's own parts, on the table and in a frame: a tab of the tab
// bar, a key the header shows, <ctrl-]> or a plugin's key under a frame, and the inside of the frame of a plugin
// watched. While a line is typed, a click does nothing.
func (m model) click(x, y int) (tea.Model, tea.Cmd) {
	if m.view != viewBoard && m.view != viewEmbed || m.asking != "" {
		return m, nil
	}
	if _, _, inside := m.inFrame(x, y); inside && m.watching() {
		m.view = viewEmbed // like a: the click goes in, the next ones are the command's
		return m, nil
	}
	// The tabs do what [ and ] do, which select mode leaves alone.
	if y == headerHeight && (m.tabbed() || m.pluginTab != "") && !m.selecting {
		if tab, ok := m.tabAt(x); ok {
			cmd := m.goToTab(tab)
			return m, cmd
		}
		return m, nil
	}
	if i, ok := m.jumpAt(x, y); ok {
		return m.jumpPlugin(i)
	}
	if key, ok := m.keyAt(x, y); ok {
		return m.update(key)
	}
	return m, nil
}

// tabAt is the place in the bar of the tab drawn at column x of the tab line.
func (m model) tabAt(x int) (int, bool) {
	_, spans := m.tabBar()
	for i, s := range spans {
		if x >= s.from && x < s.to {
			return i, true
		}
	}
	return 0, false
}

// jumpAt is the plugin whose key is drawn at a cell, under a frame.
func (m model) jumpAt(x, y int) (int, bool) {
	if m.view != viewEmbed && !m.watching() || m.selecting {
		return 0, false
	}
	lines := strings.Split(m.View(), "\n")
	if y != len(lines)-1 {
		return 0, false
	}
	line := escapes.ReplaceAllString(lines[y], "")
	for _, h := range m.jumpHints() {
		if at := strings.Index(line, h.key+h.label); at >= 0 {
			if in := x - lipgloss.Width(line[:at]); in >= 0 && in < lipgloss.Width(h.key+h.label) {
				return h.plugin, true
			}
		}
	}
	return 0, false
}

// keyAt is the key of a hint drawn at a cell: of the header, or the <ctrl-]> under a frame.
func (m model) keyAt(x, y int) (tea.KeyMsg, bool) {
	lines := strings.Split(m.View(), "\n")
	if y < 0 || y >= len(lines) {
		return tea.KeyMsg{}, false
	}
	line := escapes.ReplaceAllString(lines[y], "")
	// on is how far into text the cell is, when the line holds text there.
	on := func(text string) (int, bool) {
		at := strings.Index(line, text)
		if at < 0 {
			return 0, false
		}
		in := x - lipgloss.Width(line[:at])
		return in, in >= 0 && in < lipgloss.Width(text)
	}
	if m.view == viewEmbed && y == len(lines)-1 {
		if _, hit := on("<ctrl-]>" + m.wayOut()); hit {
			return tea.KeyMsg{Type: tea.KeyCtrlCloseBracket}, true
		}
	}
	// The header of a session shows the facts of its task in place of the keys.
	if y >= headerHeight || m.view == viewEmbed && m.pluginTab == "" {
		return tea.KeyMsg{}, false
	}
	for _, column := range m.hints() {
		if y >= len(column) {
			continue
		}
		h := column[y]
		if in, hit := on(fmt.Sprintf("%-8s%s", "<"+h.key+">", h.does)); hit {
			return hintPress(h.key, in), true
		}
	}
	return tea.KeyMsg{}, false
}

// hintPress is the key press a hint stands for, clicked this many cells into it. <[ ]> is two keys:
// [ on its first half, ] from there on.
func hintPress(key string, in int) tea.KeyMsg {
	switch key {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	case "ctrl-]":
		return tea.KeyMsg{Type: tea.KeyCtrlCloseBracket}
	case "[ ]":
		key = "]"
		if in < 3 {
			key = "["
		}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
}
