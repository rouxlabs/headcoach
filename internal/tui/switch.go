package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/rouxlabs/headcoach/internal/api"
	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/client"
	"github.com/rouxlabs/headcoach/internal/format"
	"github.com/rouxlabs/headcoach/internal/keys"
)

// switchHelp is the line under the switcher of recent tasks.
const switchHelp = "{next_task} or {down} next, {previous_task} or {up} back, {choose}, {attach} or the number go, {back} closes"

// recentMax is how many tasks the switcher lists: one key, 1 to 9 then 0, enters each.
const recentMax = 10

// switcher is the box of recent tasks: the tasks you went into, the most recent first, to go back to
// one in a key or two, the way Ctrl-Tab goes back to a browser tab. It keeps the list it opened with.
type switcher struct {
	tasks   []api.Task
	cursor  int
	current string // the task the switcher was opened from, if any
}

// recent is the last recentMax tasks you went into, the most recent first, without the done ones you
// hid.
func recent(tasks []api.Task) []api.Task {
	var out []api.Task
	for _, t := range tasks {
		if t.SeenAt > 0 && !t.Hidden {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SeenAt > out[j].SeenAt })
	return out[:min(len(out), recentMax)]
}

// newSwitcher opens the switcher on the tasks of the board. current is the task it is opened from:
// the cursor starts on the one you were in before it, as Ctrl-Tab does.
func newSwitcher(tasks []api.Task, current string) switcher {
	sw := switcher{tasks: recent(tasks), current: current}
	if len(sw.tasks) > 1 && sw.tasks[0].ID == current {
		sw.cursor = 1
	}
	return sw
}

// Previous is the task to go straight back to from current, the way Ctrl-Tab goes back to the last
// browser tab: the one the switcher opens on. Nil when you entered no other task.
func Previous(tasks []api.Task, current string) *api.Task {
	sw := newSwitcher(tasks, current)
	if len(sw.tasks) == 0 || sw.tasks[sw.cursor].ID == current {
		return nil
	}
	return &sw.tasks[sw.cursor]
}

// key moves the cursor, and says whether the switcher is done: closed, or with the task picked. A number
// picks its row, whatever else the config gives it to do.
func (sw *switcher) key(action keys.Action, key keys.Key) (done bool, picked *api.Task) {
	n := len(sw.tasks)
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if i := (int(key[0]-'0') + 9) % 10; i < n {
			return true, &sw.tasks[i]
		}
		return false, nil
	}
	switch action {
	case keys.Back:
		return true, nil
	case keys.Choose:
		if n == 0 {
			return true, nil
		}
		return true, &sw.tasks[sw.cursor]
	case keys.Down:
		if n > 0 {
			sw.cursor = (sw.cursor + 1) % n
		}
	case keys.Up:
		if n > 0 {
			sw.cursor = (sw.cursor + n - 1) % n
		}
	}
	return false, nil
}

// switchColumns are the columns of the switcher: the title last, so a narrow box cuts only its end.
var switchColumns = []column{{"#", true}, {"TASK", false}, {"STATE", false}, {"SEEN", true}, {"REPO", false},
	{"TITLE", false}}

// lines draws the list as a table, width wide at most and height lines high with its heading, the
// cursor in sight.
func (sw switcher) lines(width, height int, now time.Time) []string {
	if len(sw.tasks) == 0 {
		return []string{dim.Render("No task entered yet. The tasks you enter show here, the latest first.")}
	}
	room := max(1, height-1)
	top := max(0, min(sw.cursor-room/2, len(sw.tasks)-room))
	var rows [][]cell
	for i := top; i < min(len(sw.tasks), top+room); i++ {
		t := &sw.tasks[i]
		number := fmt.Sprint((i + 1) % 10) // 0 for the tenth, the last
		seen := c(format.Human(max(0, int(float64(now.Unix())-t.SeenAt))), dim)
		if t.ID == sw.current {
			seen = c("here", accent)
		}
		rows = append(rows, []cell{c(number, dim), c(t.Short, plain), c(t.StateName, taskStyle(t)), seen,
			c(board.Clip(t.Repo, 20), dim), c(t.Title, plain)})
	}
	return tableLines(switchColumns, nil, rows, sw.cursor-top, width)
}

// closeRounds caps the escapes closeToTable sends: nothing on the board is that many deep.
const closeRounds = 6

// recentKey takes the key of the recent tasks, which opens the switcher over whatever shows, a frame too; a box that
// waits for a key is closed first. took is false for any other key, and in the switcher, which the
// key closes itself.
func (m model) recentKey(msg tea.KeyMsg) (_ model, _ tea.Cmd, took bool) {
	if !m.keymap.Is(keys.RecentAnywhere, keyOf(msg)) || m.view == viewSwitch {
		return m, nil, false
	}
	m, cmd := m.closeBox()
	m.openSwitcher()
	return m, cmd, true
}

// openSwitcher opens the switcher of recent tasks over the view shown.
func (m *model) openSwitcher() {
	current := ""
	if m.view == viewEmbed && m.pluginTab == "" {
		current = m.session.taskID
	}
	m.switchBack, m.view = m.view, viewSwitch
	m.sw = newSwitcher(m.tasks, current)
}

// closeBox closes a box that waits for a key, the way escape does: the help, an answer, a y/n
// question, the wait for an answer, a picker or the switcher.
func (m model) closeBox() (model, tea.Cmd) {
	var cmds []tea.Cmd
	for range closeRounds {
		if !slices.Contains([]view{viewNote, viewWaiting, viewPick, viewProfile, viewSwitch}, m.view) {
			break
		}
		next, cmd := m.leave()
		m, cmds = next.(model), append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// settled is whether the board is on its table or a frame, with no view, input line or select mode
// over it.
func (m model) settled() bool {
	return m.view == viewEmbed || m.view == viewBoard && m.asking == "" && !m.selecting
}

// closeToTable closes what is open, one escape at a time, until the board is on its table or a
// frame: each view, input line and select mode is closed by its own code.
func (m model) closeToTable() (model, tea.Cmd) {
	var cmds []tea.Cmd
	for range closeRounds {
		if m.settled() {
			break
		}
		next, cmd := m.leave()
		m, cmds = next.(model), append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// switchView draws the switcher in a box over the board, the size of the popup a session opens it in:
// 80% of the width, 60% of the height.
func (m model) switchView() string {
	width, height := max(34, m.width*8/10), max(8, m.height*6/10)
	lines := m.sw.lines(width-4, max(3, height-4), time.Now()) // the border, the padding, the title and the help
	under := m
	under.view = m.switchBack
	lines = append(lines, dim.Render(m.keymap.Text(switchHelp)))
	for len(lines) < height-3 { // the box keeps the popup's size, whatever the number of tasks
		lines = append(lines, "")
	}
	return overlay(under.View(), titled("Recent tasks", strings.Join(lines, "\n")), m.width, m.height)
}

// overlay draws box over the middle of screen, width by height, leaving the rest of it in sight.
func overlay(screen, box string, width, height int) string {
	under := strings.Split(screen, "\n")
	for len(under) < height {
		under = append(under, "")
	}
	over := strings.Split(box, "\n")
	boxWidth := lipgloss.Width(box)
	x, y := max(0, (width-boxWidth)/2), max(0, (height-len(over))/2)
	for i, line := range over {
		if y+i >= len(under) {
			break
		}
		row := under[y+i]
		left := ansi.Truncate(row, x, "")
		left += strings.Repeat(" ", x-lipgloss.Width(left))
		right := ansi.TruncateLeft(row, x+boxWidth, "")
		under[y+i] = left + ansi.ResetStyle + line + ansi.ResetStyle + right
	}
	return strings.Join(under, "\n")
}

// --- the switcher on its own, in a tmux popup over a session -----------------------------

// popup is the program `hc switch` runs: the switcher alone, over the whole terminal it is given.
type popup struct {
	client  *client.Client
	keymap  keys.Map
	current string
	sw      switcher
	loaded  bool
	err     error
	picked  *api.Task
	width   int
	height  int
}

func (p popup) Init() tea.Cmd {
	c := p.client
	return func() tea.Msg {
		out, err := c.Board()
		return boardMsg{out, err}
	}
}

func (p popup) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case boardMsg:
		if msg.err != nil {
			p.err = msg.err
			return p, tea.Quit
		}
		p.sw, p.loaded = newSwitcher(msg.board.Tasks, p.current), true
	case tea.KeyMsg:
		key := keyOf(msg)
		if key == keys.CtrlC {
			return p, tea.Quit
		}
		action := p.keymap.Do(keys.OnRecent, key)
		if !p.loaded {
			if action == keys.Back {
				return p, tea.Quit
			}
			return p, nil
		}
		if done, picked := p.sw.key(action, key); done {
			p.picked = picked
			return p, tea.Quit
		}
	}
	return p, nil
}

func (p popup) View() string {
	if !p.loaded {
		return dim.Render(" Loading the recent tasks")
	}
	lines := []string{" " + accent.Render("Recent tasks")}
	for _, line := range p.sw.lines(max(20, p.width-1), max(1, p.height-3), time.Now()) {
		lines = append(lines, " "+line)
	}
	return strings.Join(append(lines, " "+dim.Render(p.keymap.Text(switchHelp))), "\n")
}

// Switch shows the switcher of recent tasks over the whole terminal, and returns the task picked; nil
// when it was closed. current is the task it is opened from, empty when none.
func Switch(c *client.Client, theme string, keymap keys.Map, current string) (*api.Task, error) {
	if err := setTheme(theme); err != nil {
		return nil, err
	}
	final, err := tea.NewProgram(popup{client: c, keymap: keymap, current: current}, tea.WithAltScreen()).Run()
	if err != nil {
		return nil, err
	}
	p := final.(popup)
	return p.picked, p.err
}
