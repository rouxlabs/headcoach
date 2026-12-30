package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/api"
	"github.com/rouxlabs/headcoach/internal/client"
	"github.com/rouxlabs/headcoach/internal/keys"
)

// seenTasks are four tasks: two entered, b the latest, one never entered, and a hidden done one
// entered last of all.
func seenTasks() []api.Task {
	a, b, never, hidden := task("aaaa0001", "running", 1), task("bbbb0001", "review", 1),
		task("nevr0001", "running", 1), task("hide0001", "done", 1)
	a.SeenAt, b.SeenAt, hidden.SeenAt = 100, 300, 400
	a.Live, b.Live = true, true
	hidden.Hidden = true
	return []api.Task{a, never, b, hidden}
}

func ids(tasks []api.Task) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.ID)
	}
	return out
}

func TestTheSwitcherListsTheTasksYouEnteredTheLatestFirst(t *testing.T) {
	sw := newSwitcher(seenTasks(), "")
	if got := strings.Join(ids(sw.tasks), " "); got != "bbbb0001 aaaa0001" || sw.cursor != 0 {
		t.Fatalf("listed %s, cursor %d", got, sw.cursor)
	}
	// Opened from inside the latest, the cursor starts on the one before it, as Ctrl-Tab does.
	if sw := newSwitcher(seenTasks(), "bbbb0001"); sw.cursor != 1 {
		t.Errorf("opened from the latest, the cursor is on %d", sw.cursor)
	}
	if sw := newSwitcher(seenTasks(), "aaaa0001"); sw.cursor != 0 {
		t.Errorf("opened from an older one, the cursor is on %d", sw.cursor)
	}

	// The cursor goes round both ways.
	for _, step := range []struct {
		key    keys.Key
		cursor int
	}{{"tab", 1}, {"tab", 0}, {"shift-tab", 1}, {"k", 0}, {"down", 1}, {"9", 1}} {
		if done, _ := typeIn(&sw, step.key); done || sw.cursor != step.cursor {
			t.Errorf("after %s: done %v, cursor %d, want %d", step.key, done, sw.cursor, step.cursor)
		}
	}
	for _, key := range []keys.Key{"enter", "a"} {
		if done, picked := typeIn(&sw, key); !done || picked == nil || picked.ID != "aaaa0001" {
			t.Errorf("%s picked %v", key, picked)
		}
	}
	if done, picked := typeIn(&sw, "1"); !done || picked == nil || picked.ID != "bbbb0001" {
		t.Errorf("1 picked %v", picked)
	}
	for _, key := range []keys.Key{"esc", "q", `ctrl-\`} {
		if done, picked := typeIn(&sw, key); !done || picked != nil {
			t.Errorf("%s: done %v, picked %v", key, done, picked)
		}
	}

	empty := newSwitcher(nil, "")
	if done, picked := typeIn(&empty, "tab"); done || picked != nil {
		t.Error("tab on an empty switcher did something")
	}
	if done, picked := typeIn(&empty, "enter"); !done || picked != nil {
		t.Error("enter on an empty switcher did not just close it")
	}
	if lines := empty.lines(80, 10, time.Unix(500, 0)); len(lines) != 1 || !strings.Contains(lines[0], "No task entered yet") {
		t.Errorf("an empty switcher shows %q", lines)
	}
}

// typeIn presses a key of the default map in a switcher.
func typeIn(sw *switcher, key keys.Key) (bool, *api.Task) {
	return sw.key(keys.Map{}.Do(keys.OnRecent, key), key)
}

// twelveTasks are twelve tasks entered, task00a1 the latest, task00l1 the oldest.
func twelveTasks() []api.Task {
	var tasks []api.Task
	for i := range 12 {
		one := task("task00"+string(rune('a'+i))+"1", "running", 1)
		one.SeenAt = float64(1000 - i)
		tasks = append(tasks, one)
	}
	return tasks
}

func TestTheSwitcherListsTheLastTen(t *testing.T) {
	sw := newSwitcher(twelveTasks(), "")
	if len(sw.tasks) != 10 || sw.tasks[9].ID != "task00j1" {
		t.Fatalf("listed %v", ids(sw.tasks))
	}
	// 0 enters the tenth, as the number in its row says.
	if done, picked := typeIn(&sw, "0"); !done || picked == nil || picked.ID != "task00j1" {
		t.Errorf("0 picked %v", picked)
	}
	two := newSwitcher(seenTasks(), "")
	if done, picked := typeIn(&two, "0"); done || picked != nil {
		t.Errorf("0 with two tasks: done %v, picked %v", done, picked)
	}
}

func TestTheSwitcherKeepsTheCursorInSight(t *testing.T) {
	sw := newSwitcher(twelveTasks(), "")
	sw.cursor = 9
	lines := sw.lines(120, 5, time.Unix(1000, 0))
	all := strings.Join(lines, "\n")
	if len(lines) != 5 || !strings.HasPrefix(strings.TrimSpace(lines[0]), "#") ||
		!strings.Contains(lines[4], "task00j1") || strings.Contains(all, "task00a1") {
		t.Errorf("the last task out of sight:\n%s", all)
	}
	// Each has the number that enters it, 0 for the tenth.
	if !strings.HasPrefix(strings.TrimSpace(lines[1]), "7 ") || !strings.HasPrefix(strings.TrimSpace(lines[4]), "0 ") {
		t.Errorf("the numbers are wrong:\n%s", all)
	}
}

func TestPreviousIsTheTaskEnteredBefore(t *testing.T) {
	for _, step := range []struct{ current, want string }{
		{"bbbb0001", "aaaa0001"}, // from the latest, the one before it
		{"aaaa0001", "bbbb0001"}, // and back
		{"", "bbbb0001"},         // from no task, the latest
		{"nevr0001", "bbbb0001"}, // from one never entered, the latest
	} {
		if got := Previous(seenTasks(), step.current); got == nil || got.ID != step.want {
			t.Errorf("Previous from %q = %v, want %s", step.current, got, step.want)
		}
	}
	only := seenTasks()[:2] // aaaa0001 entered, nevr0001 not
	if got := Previous(only, "aaaa0001"); got != nil {
		t.Errorf("Previous with no other task entered = %v", got.ID)
	}
	if got := Previous(nil, ""); got != nil {
		t.Errorf("Previous with no task = %v", got.ID)
	}
}

func TestTabOpensTheSwitcherOverTheBoard(t *testing.T) {
	d := newDaemon(t)
	m := loaded(t, d, seenTasks()...)
	m, _ = press(t, m, "tab")
	if m.view != viewSwitch {
		t.Fatalf("tab opened view %d", m.view)
	}
	screen := m.View()
	view := boxOn(t, screen)
	for _, piece := range []string{"Recent tasks", "bbbb0001", "aaaa0001", "esc closes"} {
		if !strings.Contains(view, piece) {
			t.Errorf("the switcher lacks %q:\n%s", piece, view)
		}
	}
	if strings.Contains(view, "nevr0001") || strings.Contains(view, "hide0001") {
		t.Errorf("the switcher lists a task never entered, or a hidden one:\n%s", view)
	}
	if strings.Index(view, "bbbb0001") > strings.Index(view, "aaaa0001") {
		t.Errorf("the latest is not first:\n%s", view)
	}
	// The board stays in sight around the box, as a session does around the switcher's popup.
	lines := strings.Split(screen, "\n")
	if len(lines) != m.height || !strings.HasPrefix(escapes.ReplaceAllString(lines[0], ""), "Board:") ||
		!strings.Contains(escapes.ReplaceAllString(lines[len(lines)-1], ""), "tokens") {
		t.Errorf("the board is not around the switcher:\n%s", screen)
	}
	for _, line := range lines {
		if w := lipgloss.Width(line); w > m.width {
			t.Errorf("a line is %d wide, the screen %d: %q", w, m.width, escapes.ReplaceAllString(line, ""))
		}
	}

	// esc closes it; Ctrl-\ opens it too, and enter goes into the task, the way a does.
	m, _ = press(t, m, "esc")
	if m.view != viewBoard {
		t.Fatalf("esc left view %d", m.view)
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	m = next.(model)
	if m.view != viewSwitch {
		t.Fatalf("Ctrl-\\ opened view %d", m.view)
	}
	m, cmd := press(t, m, "tab", "enter")
	if m.view != viewBoard || cmd == nil {
		t.Fatalf("enter: view %d, command %v", m.view, cmd)
	}
	run(t, m, cmd)
	want := []string{`PATCH /api/tasks/aaaa0001 {"seen":true}`, "POST /api/tasks/aaaa0001/focus"}
	if strings.Join(d.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("entering from the switcher called %q, want %q", d.calls, want)
	}
}

func TestThePopupSwitcher(t *testing.T) {
	p := popup{current: "bbbb0001"}
	if view := p.View(); !strings.Contains(view, "Loading") {
		t.Errorf("before the board comes, the popup shows %q", view)
	}
	next, _ := p.Update(tea.WindowSizeMsg{Width: 90, Height: 12})
	next, _ = next.Update(boardMsg{board: api.Tasks{Tasks: seenTasks()}})
	p = next.(popup)
	view := p.View()
	if !strings.Contains(view, "Recent tasks") || !strings.Contains(view, "here") || !strings.Contains(view, "aaaa0001") {
		t.Errorf("the popup shows:\n%s", view)
	}
	next, cmd := p.Update(tea.KeyMsg{Type: tea.KeyEnter})
	p = next.(popup)
	if p.picked == nil || p.picked.ID != "aaaa0001" || cmd == nil {
		t.Errorf("enter picked %v", p.picked)
	}

	// A daemon that does not answer ends it with the error.
	down := errors.New("no daemon")
	next, cmd = popup{}.Update(boardMsg{err: down})
	if next.(popup).err != down || cmd == nil {
		t.Error("the popup lost the error of the daemon")
	}
}

// boxOn is the text inside the box drawn over a screen: the rows from its top border to its bottom
// one, cut to its columns.
func boxOn(t *testing.T, screen string) string {
	t.Helper()
	var out []string
	from, to := -1, -1
	for _, line := range strings.Split(screen, "\n") {
		runes := []rune(escapes.ReplaceAllString(line, ""))
		if from < 0 {
			if i := strings.Index(string(runes), "╭"); i >= 0 {
				from = len([]rune(string(runes)[:i]))
				to = len([]rune(string(runes)[:strings.Index(string(runes), "╮")]))
			} else {
				continue
			}
		}
		if to >= len(runes) {
			t.Fatalf("a row of the box is cut: %q", string(runes))
		}
		out = append(out, string(runes[from:to+1]))
		if runes[from] == '╰' {
			return strings.Join(out, "\n")
		}
	}
	t.Fatalf("no box on the screen:\n%s", screen)
	return ""
}

var ctrlBackslash = tea.KeyMsg{Type: tea.KeyCtrlBackslash}

// recentOn is a board that embeds, whose tasks were entered, with a session to attach to.
func recentOn(t *testing.T) model {
	t.Helper()
	d := newDaemon(t)
	tasks := seenTasks()
	for i := range tasks {
		tasks[i].Attach = []string{"/bin/sh", "-c", "sleep 30"}
	}
	m := loaded(t, d, tasks...)
	m.embed = true
	return m
}

// picked runs the command of a pick, a batch or not, and returns the embedMsg in it.
func picked(t *testing.T, cmd tea.Cmd) embedMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("the pick asks for nothing")
	}
	switch msg := cmd().(type) {
	case embedMsg:
		return msg
	case tea.BatchMsg:
		for _, c := range msg {
			if c == nil {
				continue
			}
			if m, ok := c().(embedMsg); ok {
				return m
			}
		}
	}
	t.Fatal("the pick asks to enter nothing")
	return embedMsg{}
}

// pick presses a key in the switcher and returns the model and what it asks for.
func pick(t *testing.T, m model, key string) (model, tea.Cmd) {
	t.Helper()
	m, cmd := press(t, m, key)
	if m.view == viewSwitch {
		t.Fatalf("%s left the switcher open", key)
	}
	return m, cmd
}

// Over a session in the frame Ctrl-\ opens the switcher: the session does not get the key, esc gives
// it its keys back, and a pick enters the task picked in its place.
func TestCtrlBackslashOverASession(t *testing.T) {
	m, s, f := embeddedModel(t, 120, 30)
	m.tasks = seenTasks()
	m.client, m.embed = client.New(newDaemon(t).web.URL), true
	for i := range m.tasks {
		m.tasks[i].Attach = []string{"/bin/sh", "-c", "sleep 30"}
	}
	m = send(t, m, ctrlBackslash)
	if m.view != viewSwitch || m.session != s {
		t.Fatalf("view %d", m.view)
	}
	if screen := plainText(m.View()); !strings.Contains(screen, "back to the board") || !strings.Contains(screen, "Recent tasks") {
		t.Errorf("the switcher is not over the session:\n%s", screen)
	}
	m, _ = press(t, m, "j", "esc")
	if m.view != viewEmbed {
		t.Fatalf("esc: view %d", m.view)
	}
	m, _ = press(t, m, "x")
	f.typed(t, "x")
	if m = send(t, m, ctrlBackslash, ctrlBackslash); m.view != viewEmbed {
		t.Fatalf("the key did not close the switcher: view %d", m.view)
	}

	m, cmd := pick(t, send(t, m, ctrlBackslash), "1")
	msg := picked(t, cmd)
	m = send(t, m, msg)
	t.Cleanup(func() {
		if m.session != nil {
			m.session.hangUp()
		}
	})
	if !s.hungUp.Load() || m.session == s || m.view != viewEmbed {
		t.Errorf("view %d, the first client hung up %v", m.view, s.hungUp.Load())
	}
}

// A session or a plugin that ends while the switcher is over it leaves the switcher over the table.
func TestSwitcherOutlivesWhatItCovers(t *testing.T) {
	m, s, _ := embeddedModel(t, 120, 30)
	m.tasks = seenTasks()
	m = send(t, m, ctrlBackslash, embedEndMsg{s})
	if m.view != viewSwitch {
		t.Fatalf("view %d", m.view)
	}
	_ = m.View()
	if m, _ = press(t, m, "esc"); m.view != viewBoard {
		t.Errorf("view %d", m.view)
	}

	m, s, _ = plugin(t)
	m.view = viewEmbed
	m = send(t, m, ctrlBackslash, embedEndMsg{s})
	_ = m.View()
	if m, _ = press(t, m, "esc"); m.view != viewBoard || m.pluginTab != "" {
		t.Errorf("view %d, plugin %q", m.view, m.pluginTab)
	}
}

// Over a plugin entered the switcher takes the key from the command; esc goes back to it entered,
// and a pick leaves the plugin.
func TestCtrlBackslashOverAPlugin(t *testing.T) {
	m, s, f := plugin(t)
	m.tasks = seenTasks()
	m, _ = press(t, m, "a")
	if m = send(t, m, ctrlBackslash); m.view != viewSwitch {
		t.Fatalf("view %d", m.view)
	}
	if m, _ = press(t, m, "esc"); m.view != viewEmbed || m.session != s {
		t.Fatalf("esc: view %d, plugin %q", m.view, m.pluginTab)
	}
	m, _ = press(t, m, "x")
	f.typed(t, "x")
	m, cmd := pick(t, send(t, m, ctrlBackslash), "enter")
	if m.pluginTab != "" || m.session != nil || cmd == nil {
		t.Errorf("after a pick: view %d, plugin %q", m.view, m.pluginTab)
	}
}

// Over a typed line, the detail and the help: esc goes back, the line with its text, and a pick
// closes what is under.
func TestCtrlBackslashInEveryView(t *testing.T) {
	m, _ := press(t, recentOn(t), "/", "a", "a")
	m = send(t, m, ctrlBackslash)
	if m.view != viewSwitch || !strings.Contains(plainText(m.View()), "> aa") {
		t.Fatalf("view %d, the line is not under the switcher", m.view)
	}
	if m, _ = press(t, m, "esc"); m.view != viewBoard || m.asking != "filter" || m.input.Value() != "aa" {
		t.Fatalf("esc: view %d, line %q %q", m.view, m.asking, m.input.Value())
	}
	m, cmd := pick(t, send(t, m, ctrlBackslash), "enter")
	if m.view != viewBoard || m.asking != "" || cmd == nil {
		t.Errorf("a pick: view %d, line %q", m.view, m.asking)
	}

	for name, keys := range map[string][]string{"detail": {"enter"}, "schedules": {"S"}, "select": {"v", " "}} {
		m, _ = press(t, recentOn(t), keys...)
		view, selecting := m.view, m.selecting
		m = send(t, m, ctrlBackslash)
		if m, _ = press(t, m, "esc"); m.view != view || m.selecting != selecting {
			t.Errorf("%s: esc gave view %d", name, m.view)
		}
		m, cmd = pick(t, send(t, m, ctrlBackslash), "enter")
		if m.view != viewBoard || m.selecting || cmd == nil {
			t.Errorf("%s: a pick gave view %d, selecting %v", name, m.view, m.selecting)
		}
	}

	m, _ = press(t, recentOn(t), "?")
	if m = send(t, m, ctrlBackslash); m.view != viewSwitch || m.switchBack != viewBoard {
		t.Errorf("from the help: view %d over %d", m.view, m.switchBack)
	}
	m = recentOn(t)
	ran := false
	m.note("Park", "Park it?  y / n", func() tea.Cmd { ran = true; return nil })
	if m = send(t, m, ctrlBackslash); m.view != viewSwitch || m.switchBack != viewBoard || ran {
		t.Errorf("from a question: view %d, answered %v", m.view, ran)
	}
}
