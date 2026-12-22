package tui

import (
	"context"
	"os"
	"slices"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rouxlabs/headcoach/internal/config"
)

// pluginIndex is the place of the plugin of this name among the plugins, -1 for none.
func (m model) pluginIndex(name string) int {
	return slices.IndexFunc(m.plugins, func(p config.Plugin) bool { return p.Name == name })
}

// watching is whether the board is on the tab of a plugin and has the keys.
func (m model) watching() bool { return m.view == viewBoard && m.pluginTab != "" }

// leavePlugin takes the plugin whose tab the board is on out of the frame, and puts the board on its
// task tab. Its command runs on, and is told it lost the focus when it had it.
func (m *model) leavePlugin() tea.Cmd {
	m.session.focus(false) // syncFocus sees only what the frame shows
	m.session, m.pluginTab = nil, ""
	if m.view == viewEmbed {
		m.view = viewBoard
	}
	if m.noteBack == viewEmbed { // a note opened over the plugin closes on the board
		m.noteBack = viewBoard
	}
	return nil
}

// watchKey handles a key on the tab of a plugin being watched: there is no row to act on, so only
// the keys of the tabs, the way in, and those that leave the table do something.
func (m model) watchKey(key string) (tea.Model, tea.Cmd) {
	if m, cmd, took := m.musicKey(key); took {
		return m, cmd
	}
	var cmd tea.Cmd
	switch key {
	case "Q":
		cmd = tea.Quit
	case "[":
		cmd = m.moveTab(-1)
	case "]":
		cmd = m.moveTab(1)
	case "a", "enter":
		m.view = viewEmbed
	case "?":
		m.note("Keys (any key closes)", help, nil)
	case "tab", "ctrl+\\":
		m.view, m.sw = viewSwitch, newSwitcher(m.tasks, "")
	}
	return m, cmd
}

// showPlugin puts a plugin's command in the board's frame: the one that runs already, or one it
// starts, at the first visit of the tab and after the last one left.
func (m *model) showPlugin(p config.Plugin) tea.Cmd {
	if s := m.running[p.Name]; s != nil {
		if !s.gone() {
			s.resize(m.frameSize()) // the window may have changed while it was away
			m.session, m.pluginTab, m.view = s, p.Name, viewBoard
			return s.await()
		}
		m.dropPlugin(s)
	}
	return m.startPlugin(p)
}

// dropPlugin forgets a plugin whose command has left, and says why when it left with an error.
func (m *model) dropPlugin(s *embedded) {
	delete(m.running, s.plugin)
	if s.err != nil && !s.hungUp.Load() {
		m.say(s.plugin+" left: "+s.err.Error(), true)
	}
	s.hangUp() // closes its terminal
}

// endPlugins hangs up every plugin that runs, for the end of the board, and returns once they have
// left: one that ignores the hang-up is killed after hangUpWait, which the exit of the board must not
// cut short. A SIGKILL of the board cannot be caught: the pty closes with it, and the kernel hangs
// the command up.
func endPlugins(running map[string]*embedded) {
	late, cancel := context.WithTimeout(context.Background(), hangUpWait)
	defer cancel()
	for _, s := range running {
		s.hangUp()
	}
	for _, s := range running {
		select {
		case <-s.done:
			continue
		case <-late.Done():
		}
		if s.cmd != nil {
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		}
		select {
		case <-s.done:
		case <-time.After(hangUpWait): // something out of its process group holds the pty
		}
	}
}

// startPlugin runs the command of a plugin in the board's frame, in the workdir or the home folder.
func (m *model) startPlugin(p config.Plugin) tea.Cmd {
	dir := m.workdir
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	cols, rows := m.frameSize()
	s, err := startEmbed("", []string{"/bin/sh", "-c", p.Command}, os.Environ(), dir, cols, rows)
	if err != nil {
		m.say(p.Name+" could not start: "+err.Error(), true)
		return nil
	}
	s.plugin = p.Name
	m.running[p.Name] = s
	m.session, m.pluginTab, m.view = s, p.Name, viewBoard
	return s.await()
}
