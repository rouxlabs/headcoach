package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/rouxlabs/headcoach/internal/config"
	"github.com/rouxlabs/headcoach/internal/keys"
)

const (
	statusPoll  = 30 * time.Second // between two runs of the status commands
	statusWait  = 10 * time.Second // a stuck status command is given up on
	statusWidth = 30               // the most cells a status takes on its tab
)

// shell runs the command of a plugin. Tests replace it.
var shell = "/bin/sh"

// pluginStatus is what the status command of a plugin said last.
type pluginStatus struct {
	text    string // the first line it printed, cleaned
	failed  bool   // its last run failed
	reading bool   // a run is on its way: one at a time
}

// origin is where the board was when the key of a plugin took it there: a session in the frame,
// another plugin, watched or entered, or what was put aside. The zero value is the table.
type origin struct {
	task    string
	plugin  string
	entered bool
	aside   aside
}

// aside is what the board puts away to show a plugin: a view other than the table, the input line or
// select mode. The rest of their state stays on the model, untouched until it is put back. The zero
// value is nothing.
type aside struct {
	view      view
	asking    string
	selecting bool
}

// putBack brings back what was put aside.
func (m *model) putBack(a aside) {
	if a != (aside{}) {
		m.view, m.asking, m.selecting = a.view, a.asking, a.selecting
		m.clamp()
	}
}

type (
	// statusPollMsg asks for the next run of the status commands.
	statusPollMsg struct{}
	// statusMsg carries what the status command of a plugin printed.
	statusMsg struct {
		plugin, text string
		err          error
	}
)

// runStatus runs a status command and returns what it printed. Tests replace it.
var runStatus = func(ctx context.Context, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	// A session of its own: the command cannot prompt on the board's terminal, and what it started
	// is killed with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second // something left running may hold the output open
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = errors.New("no answer in " + statusWait.String())
	case errors.Is(err, exec.ErrWaitDelay): // the command itself left well
		err = nil
	case errors.As(err, &exit) && cleanLine(string(exit.Stderr)) != "":
		err = errors.New(cleanLine(string(exit.Stderr)))
	}
	return out, err
}

// cleanLine is the first line a command printed, without its escapes and control characters: the
// output of a command is not the board's to draw as it is.
func cleanLine(out string) string {
	line, _, _ := strings.Cut(out, "\n")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(line))
	return strings.TrimSpace(line)
}

// pluginIndex is the place of the plugin of this name among the plugins, -1 for none.
func (m model) pluginIndex(name string) int {
	return slices.IndexFunc(m.plugins, func(p config.Plugin) bool { return p.Name == name })
}

// watching is whether the board is on the tab of a plugin and has the keys.
func (m model) watching() bool { return m.view == viewBoard && m.pluginTab != "" }

// leavePlugin takes the plugin whose tab the board is on out of the frame, and puts the board on its
// task tab. Its command runs on, and is told it lost the focus when it had it. Its status is read at
// once: it may have changed in there. What the key of the plugin had put aside is put back, then
// closed as escape closes it.
func (m *model) leavePlugin() tea.Cmd {
	i := m.pluginIndex(m.pluginTab)
	m.session.focus(false) // syncFocus sees only what the frame shows
	m.session, m.pluginTab = nil, ""
	away := m.back.aside
	m.back = origin{} // the way back is good only while its plugin shows
	if m.view == viewEmbed {
		m.view = viewBoard
	}
	if m.noteBack == viewEmbed { // a note opened over the plugin closes on the board
		m.noteBack = viewBoard
	}
	if m.switchBack == viewEmbed { // so does the switcher
		m.switchBack = viewBoard
	}
	var closed tea.Cmd
	if away != (aside{}) {
		over := m.view // a command may end under the switcher or a note, which stay
		m.putBack(away)
		*m, closed = m.closeToTable()
		switch over {
		case viewSwitch:
			m.view, m.switchBack = over, viewBoard
		case viewNote:
			m.view, m.noteBack = over, viewBoard
		}
	}
	if i < 0 {
		return closed
	}
	return tea.Batch(closed, m.readStatus(m.plugins[i]))
}

// pluginKey takes the key of a plugin, in every view; a box that waits for a key is closed first.
// took is false for any other key. Text is never the key.
func (m model) pluginKey(msg tea.KeyMsg) (_ model, _ tea.Cmd, took bool) {
	key := keyOf(msg)
	i := slices.IndexFunc(m.plugins, func(p config.Plugin) bool { return p.Key != "" && keys.Key(p.Key) == key })
	if i < 0 {
		return m, nil, false
	}
	m, closed := m.closeBox()
	m, cmd := m.jumpPlugin(i)
	return m, tea.Batch(closed, cmd), true
}

// jumpPlugin does what the key of the plugin at i does: it shows the plugin entered, and from there
// goes back to where the board was.
func (m model) jumpPlugin(i int) (model, tea.Cmd) {
	name := m.plugins[i].Name
	if m.pluginTab == name {
		if m.view != viewEmbed {
			m.view = viewEmbed
			return m, nil
		}
		return m.jumpBack()
	}
	var from origin
	var left tea.Cmd
	switch {
	case m.pluginTab != "":
		from = origin{plugin: m.pluginTab, entered: m.view == viewEmbed, aside: m.back.aside}
		m.back = origin{} // what is put aside goes along to the next plugin
	case m.view == viewEmbed: // a session: left as its key leaves it
		from.task = m.session.taskID
		m.session.hangUp()
		m, left = m.leaveEmbed()
	case !m.settled():
		from.aside = aside{m.view, m.asking, m.selecting}
		m.view, m.asking, m.selecting = viewBoard, "", false
	}
	cmd := m.goToTab(len(m.tabs()) + i)
	if m.pluginTab == name { // else it could not start, and the board is on its table
		m.view, m.back = viewEmbed, from
	} else {
		m.putBack(from.aside)
	}
	return m, tea.Batch(left, cmd)
}

// jumpBack leaves the plugin shown for where its key was pressed: another plugin, as it was there, a
// session, entered again, what was put aside, or the table.
func (m model) jumpBack() (model, tea.Cmd) {
	from := m.back
	m.back = origin{} // used: leaving the plugin closes nothing
	if i := m.pluginIndex(from.plugin); i >= 0 {
		cmd := m.goToTab(len(m.tabs()) + i)
		if m.pluginTab == from.plugin {
			m.view = viewBoard
			if from.entered {
				m.view = viewEmbed
			}
			m.back.aside = from.aside
		} else {
			m.putBack(from.aside)
		}
		return m, cmd
	}
	cmd := m.leavePlugin()
	m.putBack(from.aside)
	if t := m.taskByID(from.task); t != nil {
		cmd = tea.Batch(cmd, m.attach(*t, false))
	}
	return m, cmd
}

// watchKey does an action on the tab of a plugin being watched: there is no row to act on, so only
// the tabs, the way in, and what leaves the table are left.
func (m model) watchKey(action keys.Action) (tea.Model, tea.Cmd) {
	if m, cmd, took := m.musicKey(action); took {
		return m, cmd
	}
	var cmd tea.Cmd
	switch action {
	case keys.Quit:
		cmd = tea.Quit
	case keys.PreviousTab:
		cmd = m.moveTab(-1)
	case keys.NextTab:
		cmd = m.moveTab(1)
	case keys.Attach:
		m.view = viewEmbed
	case keys.Help:
		m.note("Keys (any key closes)", m.keymap.Sheet(helpWidth, help), nil)
	case keys.Recent:
		m.openSwitcher()
	}
	return m, cmd
}

// landing is the view a plugin shows in when the board gets to its tab: entered when it asks for
// that, else watched.
func landing(p config.Plugin) view {
	if p.Enter {
		return viewEmbed
	}
	return viewBoard
}

// showPlugin puts a plugin's command in the board's frame: the one that runs already, or one it
// starts, at the first visit of the tab and after the last one left.
func (m *model) showPlugin(p config.Plugin) tea.Cmd {
	if s := m.running[p.Name]; s != nil {
		if !s.gone() {
			s.resize(m.frameSize()) // the window may have changed while it was away
			m.session, m.pluginTab, m.view = s, p.Name, landing(p)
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

// readStatus runs the status command of a plugin, unless it has none or a run is on its way.
func (m *model) readStatus(p config.Plugin) tea.Cmd {
	s := m.status[p.Name]
	if p.Status == "" || s.reading {
		return nil
	}
	s.reading = true
	m.setStatus(p.Name, s)
	name, command := p.Name, p.Status
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), statusWait)
		defer cancel()
		out, err := runStatus(ctx, command)
		if err != nil {
			return statusMsg{plugin: name, err: err}
		}
		return statusMsg{plugin: name, text: clipEnd(cleanLine(string(out)), statusWidth)}
	}
}

func (m *model) setStatus(plugin string, s pluginStatus) {
	if m.status == nil {
		m.status = map[string]pluginStatus{}
	}
	m.status[plugin] = s
}

// pluginUpdate handles what the status commands send; took is false for anything else.
func (m model) pluginUpdate(msg tea.Msg) (_ model, _ tea.Cmd, took bool) {
	switch msg := msg.(type) {
	case statusPollMsg:
		var cmds []tea.Cmd
		for _, p := range m.plugins {
			cmds = append(cmds, m.readStatus(p))
		}
		next := tea.Tick(statusPoll, func(time.Time) tea.Msg { return statusPollMsg{} })
		return m, tea.Batch(append(cmds, next)...), true
	case statusMsg:
		if msg.err != nil && !m.status[msg.plugin].failed {
			m.say(msg.plugin+" status: "+msg.err.Error(), true)
		}
		m.setStatus(msg.plugin, pluginStatus{text: msg.text, failed: msg.err != nil})
		return m, nil, true
	}
	return m, nil, false
}

// startPlugin runs the command of a plugin in the board's frame, in the workdir or the home folder.
func (m *model) startPlugin(p config.Plugin) tea.Cmd {
	dir := m.workdir
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	cols, rows := m.frameSize()
	var images func(string)
	if p.Graphics && m.term != nil {
		images = m.term.pass
	}
	s, err := startEmbed("", []string{shell, "-c", p.Command}, os.Environ(), dir, cols, rows, images)
	if err != nil {
		m.say(p.Name+" could not start: "+err.Error(), true)
		return nil
	}
	s.plugin = p.Name
	m.running[p.Name] = s
	m.session, m.pluginTab, m.view = s, p.Name, landing(p)
	return s.await()
}
