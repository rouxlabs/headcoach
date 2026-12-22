package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rouxlabs/headcoach/internal/config"
)

// plugged is a board with these profiles and one plugin, Watch, running command.
func plugged(t *testing.T, command string, profiles ...string) model {
	t.Helper()
	m := loaded(t, nil, task("emb00001", "running", 1))
	m.profiles, m.plugins = profiles, []config.Plugin{{Name: "Watch", Command: command}}
	m.tabPath = filepath.Join(t.TempDir(), "tab")
	t.Cleanup(func() { endPlugins(m.running) })
	return send(t, m, tea.WindowSizeMsg{Width: 100, Height: 24})
}

// ended waits for the end of what the frame shows, and hands the board what it sent.
func ended(t *testing.T, m model) model {
	t.Helper()
	got := make(chan tea.Msg)
	go func(s *embedded) {
		for {
			msg := s.next()()
			if _, frame := msg.(embedFrameMsg); !frame {
				got <- msg
				return
			}
		}
	}(m.session)
	select {
	case msg := <-got:
		return send(t, m, msg)
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not end")
		return m
	}
}

// The bar has the plugin after All, and after the profiles when there are two or more.
func TestPluginTabs(t *testing.T) {
	for _, tc := range []struct {
		profiles []string
		bar      string
	}{
		{[]string{"work"}, "  All   Watch   [ ] switch"},
		{[]string{"work", "home"}, "  All   work   home   Watch   [ ] switch"},
	} {
		m := plugged(t, "mytool", tc.profiles...)
		if got := text(m.tabCells()); got != tc.bar || !strings.Contains(plainText(m.View()), tc.bar) {
			t.Errorf("profiles %v: the tab line is %q, want %q", tc.profiles, got, tc.bar)
		}
	}
}

// leftAlone waits for the end of a command.
func leftAlone(t *testing.T, s *embedded) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("something of the command still runs")
	}
}

// Both ends of the bar lead to the plugin's command, which is watched: the view stays the board's.
func TestPluginReachedFromBothEnds(t *testing.T) {
	for _, keys := range [][]string{{"]", "]", "]"}, {"["}} {
		m := plugged(t, "mytool", "work", "home")
		m, cmd := press(t, m, keys...)
		if m.view != viewBoard || m.pluginTab != "Watch" || m.session == nil || cmd == nil {
			t.Fatalf("%v did not start the plugin", keys)
		}
		t.Cleanup(m.session.hangUp)
		if want := []string{"/bin/sh", "-c", "mytool"}; !slices.Equal(m.session.cmd.Args, want) {
			t.Errorf("%v runs %q", keys, m.session.cmd.Args)
		}
		if _, rows := m.frameSize(); m.session.emu.Height() != rows {
			t.Errorf("the plugin has %d rows, want the %d of the frame", m.session.emu.Height(), rows)
		}
		m = send(t, m, tea.WindowSizeMsg{Width: 90, Height: 30})
		if _, rows := m.frameSize(); m.session.emu.Height() != rows || m.session.emu.Width() != 88 {
			t.Errorf("after a resize the plugin is %dx%d", m.session.emu.Width(), m.session.emu.Height())
		}
	}
}

// ] walks over every plugin, each running on as the next tab is reached.
func TestPluginWalk(t *testing.T) {
	m := plugged(t, "sleep 30", "work")
	m.plugins = []config.Plugin{{Name: "One", Command: "sleep 30"}, {Name: "Two", Command: "sleep 30"}, {Name: "Three", Command: "sleep 30"}}
	var seen []*embedded
	for _, name := range []string{"One", "Two", "Three"} {
		m, _ = press(t, m, "]")
		if m.pluginTab != name || m.session == nil {
			t.Fatalf("] is on %q, want %q", m.pluginTab, name)
		}
		seen = append(seen, m.session)
	}
	m, _ = press(t, m, "]")
	if m.view != viewBoard || m.pluginTab != "" || m.session != nil || m.tab != "" {
		t.Errorf("] after the last plugin: view %d, tab %q, plugin %q", m.view, m.tab, m.pluginTab)
	}
	for i, s := range seen {
		if s.gone() || s.hungUp.Load() || m.running[m.plugins[i].Name] != s {
			t.Errorf("%s does not run on", m.plugins[i].Name)
		}
	}
}

// Watched, a plugin leaves the board its tab keys; the keys that act on a row do nothing.
func TestPluginWatched(t *testing.T) {
	m, _ := press(t, plugged(t, "sleep 30", "work", "home"), "[")
	s := m.session
	t.Cleanup(s.hangUp)
	for _, key := range []string{"j", "x", "p", "n", "v", "/", "S", "esc"} {
		m, _ = press(t, m, key)
		if m.view != viewBoard || m.session != s || m.asking != "" || m.selecting || m.notice != "" {
			t.Fatalf("%s did something: view %d, asking %q", key, m.view, m.asking)
		}
	}
	if m.idle() {
		t.Error("the board is idle under a running command")
	}
	if _, err := os.Stat(m.tabPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tab file was written: %v", err)
	}
	if m, _ = press(t, m, "?"); m.view != viewNote {
		t.Fatal("? did not open the help")
	}
	if m, _ = press(t, m, "x"); !m.watching() || m.session != s {
		t.Error("the help did not close on the plugin")
	}
	if m, _ = press(t, m, "tab"); m.view != viewSwitch {
		t.Error("tab did not open the recent tasks")
	}
	if m, _ = press(t, m, "esc"); !m.watching() {
		t.Error("the recent tasks did not close on the plugin")
	}
}

// plugin is a board on the tab of a plugin whose command the test plays.
func plugin(t *testing.T) (model, *embedded, *fakeSession) {
	t.Helper()
	m, s, f := embeddedModel(t, 140, 24)
	m.profiles, m.plugins = []string{"work", "home"}, []config.Plugin{{Name: "Watch", Command: "mytool"}}
	m.tab, m.tabPath = "home", filepath.Join(t.TempDir(), "tab")
	s.plugin, m.pluginTab, m.view = "Watch", "Watch", viewBoard
	s.resize(m.embedSize())
	m.running["Watch"] = s
	return m, s, f
}

// The plugin shows in the frame under the tabs, watched first; a enters it, its keys then, [ and ]
// too, and Ctrl-] comes back to watching it, never ending it.
func TestPluginInTheFrame(t *testing.T) {
	m, s, f := plugin(t)
	f.print(t, s, "hello")
	check := func(m model, hint, end, bottom string) {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		if len(lines) != 24 {
			t.Fatalf("the view has %d lines, want 24", len(lines))
		}
		bar, top := plainText(lines[headerHeight]), plainText(lines[frameTop])
		if bar != "  All   work   home   Watch   "+end || !strings.Contains(lines[headerHeight], accent.Reverse(true).Render(" Watch ")) {
			t.Errorf("the tab line is %q", lines[headerHeight])
		}
		if !strings.HasPrefix(top, "┌") || !strings.Contains(top, " Watch ") || strings.Contains(top, "session") {
			t.Errorf("the frame's top is %q", top)
		}
		if !strings.HasPrefix(plainText(lines[frameTop+1]), "│hello") || !strings.HasPrefix(plainText(lines[22]), "└") {
			t.Errorf("the frame holds %q and ends with %q", plainText(lines[frameTop+1]), plainText(lines[22]))
		}
		if got := plainText(lines[23]); strings.TrimSpace(got) != bottom {
			t.Errorf("the bottom line is %q, want %q", got, bottom)
		}
		if header := plainText(strings.Join(lines[:headerHeight], "\n")); !strings.Contains(header, hint) || strings.Contains(header, "Task:") {
			t.Errorf("the header lacks %q:\n%s", hint, header)
		}
		border := dim
		if m.view == viewEmbed {
			border = stateStyles["running"]
		}
		if !strings.HasPrefix(lines[frameTop+1], border.Render("│")) {
			t.Errorf("the border is %q", lines[frameTop+1])
		}
	}
	check(m, "<a>     enter", "[ ] switch · a enter", "<a> enter  <[ ]> tabs")
	m, _ = press(t, m, "a")
	if m.view != viewEmbed {
		t.Fatal("a did not enter")
	}
	check(m, "<ctrl-]> board keys", "ctrl-] board keys", "<ctrl-]> board keys")
	m, _ = press(t, m, "[", "]")
	f.typed(t, "[]")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if !m.watching() || m.session != s || s.hungUp.Load() {
		t.Fatalf("Ctrl-] left view %d, the command hung up: %v", m.view, s.hungUp.Load())
	}
	f.print(t, s, "\r\nstill drawing")
	if !strings.Contains(plainText(m.View()), "still drawing") {
		t.Error("the frame watched does not show what the command prints")
	}
	if _, err := os.Stat(m.tabPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tab file was written: %v", err)
	}
}

// With the mouse on, a click inside the frame watched enters, like a; with it off, nothing is taken.
func TestPluginClickEnters(t *testing.T) {
	m, _, _ := plugin(t)
	if m = send(t, m, click(5, frameTop+3)); !m.watching() {
		t.Error("a click was taken with the mouse off")
	}
	m.mouseOn = true
	if m = send(t, m, click(0, frameTop+3)); !m.watching() {
		t.Error("a click on the border entered")
	}
	if m = send(t, m, click(5, frameTop+3)); m.view != viewEmbed {
		t.Error("a click in the frame did not enter")
	}
}

// A session attached from the recent tasks takes the frame, and the plugin runs on.
func TestPluginGivesWayToASession(t *testing.T) {
	m, s, _ := plugin(t)
	m = send(t, m, embedMsg{taskID: "emb00001", argv: []string{"/bin/sh", "-c", "sleep 30"}})
	t.Cleanup(m.session.hangUp)
	if m.view != viewEmbed || m.pluginTab != "" || m.session == s || s.hungUp.Load() || m.running["Watch"] != s {
		t.Errorf("view %d, plugin %q", m.view, m.pluginTab)
	}
}

// A command that leaves with an error says so on the task tab; one hung up does not.
func TestPluginLeftWithAnError(t *testing.T) {
	m, _ := press(t, plugged(t, "exit 3", "work"), "]")
	m = ended(t, m)
	if m.view != viewBoard || m.pluginTab != "" || m.session != nil || m.notice != "Watch left: exit status 3" || !m.noticeAlarm {
		t.Errorf("view %d, notice %q", m.view, m.notice)
	}
	m, _ = press(t, plugged(t, "exit 0", "work"), "]", "a")
	if m = ended(t, m); m.view != viewBoard || m.pluginTab != "" || m.notice != "" {
		t.Errorf("a command that left well gave view %d, %q", m.view, m.notice)
	}
	m, _ = press(t, plugged(t, "sleep 30", "work"), "]")
	m.session.hungUp.Store(true)
	_ = m.session.cmd.Process.Kill()
	if m = ended(t, m); m.notice != "" {
		t.Errorf("a command hung up gave %q", m.notice)
	}
}

// The end of the board ends every plugin, and what each started: it returns once all have left.
func TestPluginsEndWithTheBoard(t *testing.T) {
	m := plugged(t, "", "work")
	m.plugins = []config.Plugin{{Name: "One", Command: "sleep 30; true"}, {Name: "Two", Command: "sleep 30; true"}}
	m, _ = press(t, m, "]", "]", "]")
	one, two := m.running["One"], m.running["Two"]
	if one == nil || two == nil {
		t.Fatal("the plugins do not run")
	}
	time.Sleep(200 * time.Millisecond) // let each shell start its child
	endPlugins(m.running)
	if !one.gone() || !two.gone() {
		t.Error("something of a command still runs")
	}
}

// A command that ignores the hang-up is killed a moment later, before the board has ended.
func TestPluginIgnoresHangUp(t *testing.T) {
	saved := hangUpWait
	hangUpWait = 200 * time.Millisecond
	t.Cleanup(func() { hangUpWait = saved })
	m, _ := press(t, plugged(t, `trap "" HUP; echo ready; sleep 30`, "work"), "]")
	s := m.session
	select {
	case <-s.dirty: // the trap is set
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not start")
	}
	start := time.Now()
	endPlugins(m.running)
	if took := time.Since(start); !s.gone() || took < hangUpWait {
		t.Errorf("returned after %s, the command gone: %v", took, s.gone())
	}
}

// Back on its tab, a plugin is as it was: the same command, its screen there at once.
func TestPluginRunsOnWhileAway(t *testing.T) {
	m, s, f := plugin(t)
	s.await() // the wait for its next frame is on its way
	m, _ = press(t, m, "]")
	if m.pluginTab != "" || m.session != nil || s.hungUp.Load() {
		t.Fatalf("] left view %d, plugin %q", m.view, m.pluginTab)
	}
	f.print(t, s, "printed while away")
	next, cmd := m.Update(embedFrameMsg{s}) // the wait left over
	if m = next.(model); cmd != nil || s.waiting {
		t.Error("a plugin not shown is waited for")
	}
	m, cmd = press(t, m, "[")
	if m.session != s || cmd == nil || !s.waiting {
		t.Fatalf("[ did not come back to the command: plugin %q", m.pluginTab)
	}
	if !strings.Contains(plainText(m.View()), "printed while away") {
		t.Error("the screen lacks what was printed while away")
	}
}

// A quick return finds the wait still on its way, and asks for no second one.
func TestPluginOneWait(t *testing.T) {
	m, s, _ := plugin(t)
	s.await()
	m, cmd := press(t, m, "]", "[")
	if m.session != s || cmd != nil || !s.waiting {
		t.Error("a second wait was asked for")
	}
}

// Two plugins visited both run, and going from one to the other hangs up neither.
func TestTwoPluginsRun(t *testing.T) {
	m := plugged(t, "", "work")
	m.plugins = []config.Plugin{{Name: "One", Command: "sleep 30"}, {Name: "Two", Command: "sleep 30"}}
	m, _ = press(t, m, "]")
	one := m.session
	m, _ = press(t, m, "]")
	two := m.session
	if m, _ = press(t, m, "["); m.session != one || len(m.running) != 2 || one.hungUp.Load() || two.hungUp.Load() {
		t.Errorf("%d plugins run", len(m.running))
	}
}

// A window resize reaches a plugin in the background only when its tab shows again.
func TestPluginResizedOnReturn(t *testing.T) {
	m, s, _ := plugin(t)
	m, _ = press(t, m, "]")
	cols, rows := s.emu.Width(), s.emu.Height()
	m = send(t, m, tea.WindowSizeMsg{Width: 90, Height: 30})
	if s.emu.Width() != cols || s.emu.Height() != rows {
		t.Fatal("the resize reached a plugin not shown")
	}
	m, _ = press(t, m, "[")
	if cols, rows := m.frameSize(); s.emu.Width() != cols || s.emu.Height() != rows {
		t.Errorf("after the return the plugin is %dx%d", s.emu.Width(), s.emu.Height())
	}
}

// A command that left in the background is started again at the next visit, and says why once,
// whether the board heard of its end before the visit or at it.
func TestPluginLeftInTheBackground(t *testing.T) {
	for _, heard := range []bool{true, false} {
		m, _ := press(t, plugged(t, "sleep 0.2; exit 3", "work"), "]")
		s := m.session
		m, _ = press(t, m, "]")
		leftAlone(t, s)
		if heard {
			m = send(t, m, embedEndMsg{s})
			if m.notice != "Watch left: exit status 3" || len(m.running) != 0 || m.pluginTab != "" {
				t.Fatalf("notice %q, %d running", m.notice, len(m.running))
			}
			m.notice = ""
		}
		m, _ = press(t, m, "]")
		if m.pluginTab != "Watch" || m.session == s || m.session == nil || m.running["Watch"] != m.session {
			t.Fatalf("heard %v: the command was not started again", heard)
		}
		if want := map[bool]string{true: "", false: "Watch left: exit status 3"}[heard]; m.notice != want {
			t.Errorf("heard %v: notice %q, want %q", heard, m.notice, want)
		}
		m.notice = ""
		if m = send(t, m, embedEndMsg{s}); m.notice != "" || m.pluginTab != "Watch" {
			t.Errorf("heard %v: the old end said %q", heard, m.notice)
		}
	}
}

// With one profile there is no tab per profile: a tab saved earlier is not restored, and All is lit.
func TestPluginOneProfileSavedTab(t *testing.T) {
	m := plugged(t, "mytool", "work")
	if err := writeTab(m.tabPath, "work"); err != nil {
		t.Fatal(err)
	}
	m.readTab()
	if m.tab != "" || !strings.Contains(render(m.tabCells()), accent.Reverse(true).Render(" All ")) {
		t.Errorf("tab %q, bar %q", m.tab, text(m.tabCells()))
	}
}

// A plugin has the focus only once entered: one that asks for the changes while watched is told at
// once that it does not.
func TestPluginFocus(t *testing.T) {
	m, s, f := plugin(t)
	m = send(t, m, tea.WindowSizeMsg{Width: 140, Height: 24})
	f.print(t, s, "\x1b[?1004h")
	f.typed(t, "\x1b[O")
	m, _ = press(t, m, "a")
	f.typed(t, "\x1b[I")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	f.typed(t, "\x1b[O")
	m = send(t, m, tea.BlurMsg{}, tea.FocusMsg{}, tea.BlurMsg{})
	m, _ = press(t, m, "a") // entered while the terminal is blurred: still no focus, nothing to say
	m = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	f.typed(t, "x")
	send(t, m, tea.FocusMsg{})
	f.typed(t, "\x1b[I")
}

// A plugin whose tab is left while entered is told once that it lost the focus. It comes back
// watched, and gets the focus at a.
func TestPluginFocusOnLeaving(t *testing.T) {
	m, s, f := plugin(t)
	m = send(t, m, tea.WindowSizeMsg{Width: 140, Height: 24})
	f.print(t, s, "\x1b[?1004h")
	f.typed(t, "\x1b[O")
	m, _ = press(t, m, "a")
	f.typed(t, "\x1b[I")
	m.moveTab(1) // entered, only a click leaves the tab: it moves like this
	f.typed(t, "\x1b[O")
	m, _ = press(t, m, "[")
	if m.session != s || !m.watching() {
		t.Fatalf("[ did not come back: view %d, plugin %q", m.view, m.pluginTab)
	}
	m, _ = press(t, m, "a")
	f.typed(t, "\x1b[I") // nothing was sent on the way back, or this would read it first
}

// A session that asks for the changes while it has the focus is told nothing.
func TestEmbedFocusAsked(t *testing.T) {
	m, s, f := embeddedModel(t, 80, 24)
	m = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	f.print(t, s, "\x1b[?1004h")
	send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	f.typed(t, "x")
}
