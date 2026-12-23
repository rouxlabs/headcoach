package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/client"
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

// A plugin that asks to be entered is, as soon as ] or a click lands on its tab: the next key is
// the command's. Ctrl-] gives the keys back, and ] then walks on to a plugin that does not ask.
func TestPluginEnteredOnLanding(t *testing.T) {
	for _, land := range []func(model) model{
		func(m model) model { m, _ = press(t, m, "]", "]", "]"); return m },
		func(m model) model { return pressOn(t, m, headerHeight, " One ") },
	} {
		m := clickable(t)
		m.plugins[0].Command, m.plugins[0].Enter = "stty raw -echo; echo ready; cat -v", true
		m = land(m)
		s := m.session
		if m.view != viewEmbed || m.pluginTab != "One" || s == nil {
			t.Fatalf("view %d, plugin %q", m.view, m.pluginTab)
		}
		onScreen(t, s, "ready")
		m, _ = press(t, m, "]")
		onScreen(t, s, "]")
		m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
		if !m.watching() || m.session != s {
			t.Fatalf("Ctrl-] left view %d, plugin %q", m.view, m.pluginTab)
		}
		if m, _ = press(t, m, "a"); m.view != viewEmbed {
			t.Fatal("a did not enter again")
		}
		m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
		if m, _ = press(t, m, "]"); !m.watching() || m.pluginTab != "Two" {
			t.Errorf("] is on view %d, plugin %q", m.view, m.pluginTab)
		}
		if m, _ = press(t, m, "["); m.view != viewEmbed || m.session != s {
			t.Errorf("back on its tab the plugin is not entered: view %d", m.view)
		}
	}
}

// A plugin that asks to be entered and cannot start leaves the board on its table.
func TestPluginEnteredCannotStart(t *testing.T) {
	m := plugged(t, "mytool", "work")
	m.plugins[0].Enter = true
	saved := shell
	shell = filepath.Join(t.TempDir(), "gone")
	t.Cleanup(func() { shell = saved })
	m, _ = press(t, m, "]")
	if m.view != viewBoard || m.pluginTab != "" || m.session != nil || !m.noticeAlarm {
		t.Errorf("view %d, plugin %q, notice %q", m.view, m.pluginTab, m.notice)
	}
}

// onScreen waits for the screen of the command to hold text.
func onScreen(t *testing.T, s *embedded, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(plainText(strings.Join(s.lines(), "\n")), text) {
		if time.Now().After(deadline) {
			t.Fatalf("the screen does not show %q:\n%s", text, strings.Join(s.lines(), "\n"))
		}
		time.Sleep(5 * time.Millisecond)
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

// fakeStatus replaces the runner of the status commands: it prints out, and records what was asked.
func fakeStatus(t *testing.T, out string, err error) *[]string {
	t.Helper()
	var ran []string
	saved := runStatus
	runStatus = func(_ context.Context, command string) ([]byte, error) {
		ran = append(ran, command)
		return []byte(out), err
	}
	t.Cleanup(func() { runStatus = saved })
	return &ran
}

// statused is a board whose plugin Watch has a status command, after a plugin that has none.
func statused(t *testing.T) model {
	t.Helper()
	m := plugged(t, "sleep 30", "work")
	m.plugins = []config.Plugin{{Name: "Top", Command: "top"}, {Name: "Watch", Command: "sleep 30", Status: "mytool status"}}
	return m
}

// statusOf runs the status command of Watch as the poll does, and hands its answer to the board.
func statusOf(t *testing.T, m model) model {
	t.Helper()
	cmd := m.readStatus(m.plugins[1])
	if cmd == nil {
		t.Fatal("the status command did not run")
	}
	return send(t, m, cmd())
}

// The first line a status command printed shows on its tab, cleaned and cut; nothing leaves the name.
func TestPluginStatus(t *testing.T) {
	for out, want := range map[string]string{
		"3 new\n":                       " Watch 3 new ",
		"  4 done  \nsecond line\n":     " Watch 4 done ",
		"\x1b[31m1 new\x1b[0m\n":        " Watch 1 new ",
		"\x1b]0;title\abell\a and\ttab": " Watch bell andtab ",
		"":                              " Watch ",
		strings.Repeat("x", statusWidth+10) + "\n": " Watch " + strings.Repeat("x", statusWidth-1) + "… ",
	} {
		ran := fakeStatus(t, out, nil)
		m := statusOf(t, statused(t))
		if got, bar := text(m.tabCells()), "  All   Top  "+want+"  [ ] switch"; got != bar {
			t.Errorf("%q: the tab line is %q, want %q", out, got, bar)
		}
		if !slices.Equal(*ran, []string{"mytool status"}) || m.notice != "" {
			t.Errorf("%q: ran %q, notice %q", out, *ran, m.notice)
		}
	}
}

// The status is in the accent style until its tab is lit, and stays on the bar over the frame.
func TestPluginStatusOnTheBar(t *testing.T) {
	fakeStatus(t, "3 new", nil)
	m := statusOf(t, statused(t))
	if !strings.Contains(render(m.tabCells()), accent.Render(" 3 new")) {
		t.Errorf("the tab line is %q", render(m.tabCells()))
	}
	m, _ = press(t, m, "[")
	t.Cleanup(m.session.hangUp)
	if bar := render(m.tabCells()); !strings.Contains(bar, accent.Reverse(true).Render(" 3 new")) || !strings.Contains(plainText(m.View()), " Watch 3 new ") {
		t.Errorf("over the frame the tab line is %q", bar)
	}
}

// A failure shows ? in place of the text, and says why once, until a run goes well again.
func TestPluginStatusFails(t *testing.T) {
	fakeStatus(t, "3 new", nil)
	m := statusOf(t, statused(t))
	fakeStatus(t, "half an answer", errors.New("no token"))
	m = statusOf(t, m)
	if got := text(m.tabCells()); !strings.Contains(got, " Watch ? ") || strings.Contains(got, "new") {
		t.Errorf("the tab line is %q", got)
	}
	if m.notice != "Watch status: no token" || !m.noticeAlarm {
		t.Errorf("notice %q", m.notice)
	}
	m.notice = ""
	if m = statusOf(t, m); m.notice != "" {
		t.Errorf("the second failure said %q", m.notice)
	}
	fakeStatus(t, "", nil)
	m = statusOf(t, m)
	fakeStatus(t, "", errors.New("no network"))
	if m = statusOf(t, m); m.notice != "Watch status: no network" {
		t.Errorf("after a good run the failure said %q", m.notice)
	}
}

// The poll reads the plugins that have a status, one run at a time each.
func TestPluginStatusPoll(t *testing.T) {
	fakeStatus(t, "1 new", nil)
	m := statused(t)
	m, cmd, took := m.pluginUpdate(statusPollMsg{})
	if !took || cmd == nil || !m.status["Watch"].reading {
		t.Fatal("the poll did not read")
	}
	if _, asked := m.status["Top"]; asked {
		t.Error("a plugin with no status was run")
	}
	if m.readStatus(m.plugins[1]) != nil {
		t.Error("a second run started while the first is on its way")
	}
	if m = send(t, m, statusMsg{plugin: "Watch", text: "1 new"}); m.status["Watch"].reading {
		t.Error("the run is still marked on its way")
	}
}

// A command that ends in the background has its status read, like one that ends on its tab.
func TestPluginStatusReadOnEndInBackground(t *testing.T) {
	fakeStatus(t, "", nil)
	m := statused(t)
	m.plugins[1].Command = "exit 0"
	m, _ = press(t, m, "[")
	s := m.session
	m, _ = press(t, m, "]")
	leftAlone(t, s)
	m.status["Watch"] = pluginStatus{} // as after the run the leaving asked for
	if m = send(t, m, embedEndMsg{s}); !m.status["Watch"].reading {
		t.Error("the end of the command did not read the status")
	}
}

// Leaving the tab of a plugin reads its status, whether a key or the command's end did; giving the
// keys back with Ctrl-] stays on the tab and reads nothing.
func TestPluginStatusReadOnLeaving(t *testing.T) {
	fakeStatus(t, "", nil)
	m, _ := press(t, statused(t), "[", "a")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if m.status["Watch"].reading {
		t.Fatal("the status was read on the tab")
	}
	if m, _ = press(t, m, "]"); !m.status["Watch"].reading {
		t.Error("] did not read the status")
	}
	m = statused(t)
	m.plugins[1].Command = "exit 0"
	m, _ = press(t, m, "[")
	if m = ended(t, m); !m.status["Watch"].reading {
		t.Error("the end of the command did not read the status")
	}
}

// pressOn clicks the middle of the first text on line row of the screen.
func pressOn(t *testing.T, m model, row int, text string) model {
	t.Helper()
	line := plainText(strings.Split(m.View(), "\n")[row])
	at := strings.Index(line, text)
	if at < 0 {
		t.Fatalf("no %q on line %d: %q", text, row, line)
	}
	return send(t, m, click(lipgloss.Width(line[:at])+lipgloss.Width(text)/2, row))
}

// clickable is a board with the mouse on, two profiles and two plugins.
func clickable(t *testing.T) model {
	t.Helper()
	fakeStatus(t, "", nil)
	m := plugged(t, "sleep 30", "work", "home")
	m.plugins = []config.Plugin{{Name: "One", Command: "sleep 30"}, {Name: "Two", Command: "sleep 30"}}
	m.mouseOn = true
	return send(t, m, tea.WindowSizeMsg{Width: 140, Height: 24})
}

func TestClickOnTabs(t *testing.T) {
	m := clickable(t)
	for _, want := range []struct{ name, tab, plugin string }{
		{"work", "work", ""}, {"home", "home", ""}, {"One", "home", "One"},
		{"Two", "home", "Two"}, {"All", "", ""},
	} {
		m = pressOn(t, m, headerHeight, " "+want.name+" ")
		if m.view != viewBoard || m.tab != want.tab || m.pluginTab != want.plugin {
			t.Fatalf("a click on %s: view %d, tab %q, plugin %q", want.name, m.view, m.tab, m.pluginTab)
		}
		if m.session != nil {
			t.Cleanup(m.session.hangUp)
		}
	}
	for _, at := range [][2]int{{0, headerHeight}, {100, headerHeight}, {135, 2}} { // beside the tabs, the logo
		if got := send(t, m, click(at[0], at[1])); got.view != viewBoard || got.tab != "" || got.pluginTab != "" || got.notice != "" {
			t.Errorf("a click at %v did something", at)
		}
	}
	m.mouseOn = false
	if m = pressOn(t, m, headerHeight, " work "); m.tab != "" {
		t.Error("a click was taken with the mouse off")
	}
}

// From a plugin entered, a click on another tab leaves it running; one on its own tab changes
// nothing.
func TestClickAwayFromAPlugin(t *testing.T) {
	m := pressOn(t, clickable(t), headerHeight, " One ")
	s := m.session
	m, _ = press(t, m, "a")
	if m = pressOn(t, m, headerHeight, " One "); m.view != viewEmbed || m.session != s || s.hungUp.Load() {
		t.Fatal("a click on its own tab left the plugin")
	}
	if m = pressOn(t, m, headerHeight, " work "); m.view != viewBoard || m.tab != "work" || m.session != nil || s.hungUp.Load() || m.running["One"] != s {
		t.Errorf("view %d, tab %q, the command hung up: %v", m.view, m.tab, s.hungUp.Load())
	}
}

// A click on another tab takes the focus from a plugin entered, once; coming back gives none.
func TestClickAwayBlursThePlugin(t *testing.T) {
	m, s, f := plugin(t)
	m.mouseOn = true
	m = send(t, m, tea.WindowSizeMsg{Width: 140, Height: 24})
	f.print(t, s, "\x1b[?1004h")
	f.typed(t, "\x1b[O")
	m, _ = press(t, m, "a")
	f.typed(t, "\x1b[I")
	m = pressOn(t, m, headerHeight, " work ")
	f.typed(t, "\x1b[O")
	if m = pressOn(t, m, headerHeight, " Watch "); m.session != s || !m.watching() {
		t.Fatalf("a click did not come back: view %d, plugin %q", m.view, m.pluginTab)
	}
	m, _ = press(t, m, "a")
	f.typed(t, "\x1b[I") // nothing was sent on the way back, or this would read it first
}

func TestClickOnKeys(t *testing.T) {
	m := pressOn(t, clickable(t), 2, "<n>")
	if m.asking != "newdir" {
		t.Fatalf("<n> on the board asked %q", m.asking)
	}
	if m = pressOn(t, m, headerHeight, " One "); m.pluginTab != "" {
		t.Error("a click changed tab while a line was typed")
	}
	m = pressOn(t, clickable(t), headerHeight, " One ")
	t.Cleanup(m.session.hangUp)
	if m = pressOn(t, m, 0, "<a>"); m.view != viewEmbed {
		t.Fatal("<a> did not enter")
	}
	for _, row := range []int{0, 23} { // the header, the bottom line
		if m = pressOn(t, m, row, "<ctrl-]>"); !m.watching() {
			t.Fatalf("<ctrl-]> on line %d did not give the keys back", row)
		}
		m, _ = press(t, m, "a")
	}
	// <ctrl-]> leaves a session too, whose header shows no keys.
	m, _, _ = embeddedModel(t, 140, 24)
	m.mouseOn = true
	if m = pressOn(t, m, 23, "<ctrl-]>"); m.view != viewBoard || m.session != nil {
		t.Error("<ctrl-]> did not leave the session")
	}
}

// The two halves of <[ ]> are its two keys: [ goes back to the tab before the plugin, ] on to the next.
func TestClickOnTheTabKeys(t *testing.T) {
	for in, want := range map[int]string{1: "", 3: "Two"} {
		m := pressOn(t, clickable(t), headerHeight, " One ")
		t.Cleanup(m.session.hangUp)
		line := plainText(strings.Split(m.View(), "\n")[1])
		m = send(t, m, click(lipgloss.Width(line[:strings.Index(line, "<[ ]>")])+in, 1))
		if m.session != nil {
			t.Cleanup(m.session.hangUp)
		}
		if m.pluginTab != want || want == "" && m.tab != "home" {
			t.Errorf("cell %d of <[ ]>: tab %q, plugin %q", in, m.tab, m.pluginTab)
		}
	}
}

// keyed is a board with a session on its table and two plugins with a key, One with f2 and Two with
// ctrl-g.
func keyed(t *testing.T) model {
	t.Helper()
	m := clickable(t)
	m.tasks = append(m.tasks, task("emb00002", "running", 1))
	m.rebuild()
	m.plugins[0].Key, m.plugins[1].Key = "f2", "ctrl-g"
	t.Cleanup(func() { endPlugins(m.running) })
	return m
}

var (
	f2    = tea.KeyMsg{Type: tea.KeyF2}
	ctrlG = tea.KeyMsg{Type: tea.KeyCtrlG}
)

// From the table the key shows its plugin entered, and pressed again the table, on the same tab and
// row. A tab reached with ] has nothing to go back to: the key enters it, then goes to the table.
func TestPluginKeyFromTheTable(t *testing.T) {
	m, _ := press(t, keyed(t), "]", "j")
	cursor := m.cursor
	m = send(t, m, f2)
	if m.view != viewEmbed || m.pluginTab != "One" || m.session == nil {
		t.Fatalf("view %d, plugin %q", m.view, m.pluginTab)
	}
	if m = send(t, m, f2); m.view != viewBoard || m.pluginTab != "" || m.session != nil || m.tab != "work" || m.cursor != cursor {
		t.Fatalf("back: view %d, plugin %q, tab %q, row %d, want row %d", m.view, m.pluginTab, m.tab, m.cursor, cursor)
	}
	m, _ = press(t, m, "]", "]")
	if !m.watching() || m.pluginTab != "One" {
		t.Fatalf("view %d, plugin %q", m.view, m.pluginTab)
	}
	if m = send(t, m, f2); m.view != viewEmbed || m.pluginTab != "One" {
		t.Fatalf("on its tab the key did not enter: view %d", m.view)
	}
	if m = send(t, m, f2); m.view != viewBoard || m.pluginTab != "" {
		t.Errorf("view %d, plugin %q", m.view, m.pluginTab)
	}
}

// The way back is forgotten once the tab of the plugin is left another way.
func TestPluginKeyForgets(t *testing.T) {
	m := send(t, keyed(t), ctrlG, f2)
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	m, _ = press(t, m, "]", "[")
	if m = send(t, m, f2, f2); m.view != viewBoard || m.pluginTab != "" {
		t.Errorf("view %d, plugin %q", m.view, m.pluginTab)
	}
}

// From another plugin the key goes there and back, entered or watched as it was.
func TestPluginKeyBetweenPlugins(t *testing.T) {
	m := send(t, keyed(t), f2)
	one := m.session
	if m = send(t, m, ctrlG); m.view != viewEmbed || m.pluginTab != "Two" {
		t.Fatalf("view %d, plugin %q", m.view, m.pluginTab)
	}
	if m = send(t, m, ctrlG); m.view != viewEmbed || m.session != one {
		t.Fatalf("back to One entered: view %d, plugin %q", m.view, m.pluginTab)
	}
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if m = send(t, m, ctrlG, ctrlG); !m.watching() || m.session != one || one.hungUp.Load() {
		t.Errorf("back to One watched: view %d, plugin %q", m.view, m.pluginTab)
	}
}

// From a session in the frame the key hangs its client up and shows the plugin, and pressed again
// asks to enter the session again; a task gone meanwhile leaves the table.
func TestPluginKeyFromASession(t *testing.T) {
	d := newDaemon(t)
	for _, gone := range []bool{false, true} {
		m := keyed(t)
		m.client, m.embed = client.New(d.web.URL), true
		m.tasks[0].Attach = []string{"/bin/sh", "-c", "sleep 30"}
		m = send(t, m, embedMsg{taskID: "emb00001", argv: []string{"/bin/sh", "-c", "sleep 30"}})
		s := m.session
		if s == nil || m.view != viewEmbed {
			t.Fatal("the session is not in the frame")
		}
		t.Cleanup(s.hangUp)
		m = send(t, m, f2)
		if m.view != viewEmbed || m.pluginTab != "One" || !s.hungUp.Load() {
			t.Fatalf("view %d, plugin %q, hung up %v", m.view, m.pluginTab, s.hungUp.Load())
		}
		if gone {
			m.tasks = nil
		}
		next, cmd := m.Update(f2)
		if m = next.(model); m.view != viewBoard || m.pluginTab != "" || m.session != nil {
			t.Fatalf("back: view %d, plugin %q", m.view, m.pluginTab)
		}
		if gone != (cmd == nil) {
			t.Fatalf("task gone %v: a command %v", gone, cmd != nil)
		}
		if !gone {
			if msg, ok := cmd().(embedMsg); !ok || msg.taskID != "emb00001" {
				t.Errorf("the session is not asked for again: %#v", msg)
			}
		}
	}
}

// The board takes the key before the frame does, of a session and of a plugin; every other key still
// goes to it.
func TestPluginKeyNotPassedOn(t *testing.T) {
	m, s, f := plugin(t)
	m.plugins = append(m.plugins, config.Plugin{Name: "Two", Command: "sleep 30", Key: "f2"})
	t.Cleanup(func() { endPlugins(m.running) })
	m, _ = press(t, m, "a")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlG})
	f.typed(t, "\a")
	if m = send(t, m, f2); m.pluginTab != "Two" {
		t.Fatalf("plugin %q", m.pluginTab)
	}
	if m = send(t, m, f2); m.session != s {
		t.Fatalf("plugin %q", m.pluginTab)
	}
	m, _ = press(t, m, "x")
	f.typed(t, "x")

	m, _, f = embeddedModel(t, 100, 24)
	m.plugins = []config.Plugin{{Name: "Watch", Command: "sleep 30", Key: "ctrl-g"}}
	m.running = map[string]*embedded{}
	t.Cleanup(func() { endPlugins(m.running) })
	m, _ = press(t, m, "x")
	f.typed(t, "x")
	if m = send(t, m, ctrlG); m.pluginTab != "Watch" || m.view != viewEmbed {
		t.Fatalf("view %d, plugin %q", m.view, m.pluginTab)
	}
	f.typed(t, "")
}

// Text that spells the key is text.
func TestPluginKeyIsNotText(t *testing.T) {
	m := keyed(t)
	for _, msg := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("f2")},
		{Type: tea.KeyF2, Paste: true},
	} {
		if m = send(t, m, msg); m.pluginTab != "" {
			t.Errorf("%#v went to the plugin", msg)
		}
	}
}

// A plugin that cannot start leaves the board on its table, with nothing to go back to.
func TestPluginKeyCannotStart(t *testing.T) {
	m := keyed(t)
	saved := shell
	shell = filepath.Join(t.TempDir(), "gone")
	t.Cleanup(func() { shell = saved })
	if m = send(t, m, f2); m.view != viewBoard || m.pluginTab != "" || !m.noticeAlarm || m.back != (origin{}) {
		t.Errorf("view %d, plugin %q, notice %q", m.view, m.pluginTab, m.notice)
	}
}

// The tab shows the key, and the line under a frame says what it does; a click on it presses it.
func TestPluginKeyShown(t *testing.T) {
	m := keyed(t)
	if bar := text(m.tabCells()); !strings.Contains(bar, " One <f2>   Two <ctrl-g> ") {
		t.Errorf("the tab line is %q", bar)
	}
	bottom := func(m model) string {
		lines := strings.Split(m.View(), "\n")
		return strings.TrimSpace(plainText(lines[len(lines)-1]))
	}
	m = send(t, m, f2)
	if got, want := bottom(m), "<ctrl-]> board keys  <f2> back  <ctrl-g> Two"; got != want {
		t.Errorf("entered, the bottom line is %q, want %q", got, want)
	}
	m = pressOn(t, m, 23, "<ctrl-g> Two")
	if m.pluginTab != "Two" || m.view != viewEmbed {
		t.Fatalf("a click gave view %d, plugin %q", m.view, m.pluginTab)
	}
	m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if got, want := bottom(m), "<a> enter  <[ ]> tabs  <f2> One  <ctrl-g> Two"; got != want {
		t.Errorf("watched, the bottom line is %q, want %q", got, want)
	}
	if m = pressOn(t, m, 23, "<f2> One"); m.pluginTab != "One" || m.view != viewEmbed {
		t.Errorf("a click while watched gave view %d, plugin %q", m.view, m.pluginTab)
	}
	m, _, _ = embeddedModel(t, 140, 24)
	m.plugins = []config.Plugin{{Name: "Watch", Command: "mytool", Key: "f2"}}
	if got, want := bottom(m), "<ctrl-]> back to the board  <f2> Watch"; got != want {
		t.Errorf("in a session the bottom line is %q, want %q", got, want)
	}
}

// On a typed line the key shows the plugin entered, which gets the keys; pressed again the line is
// back with its text and its cursor, and enter sends it where it was going.
func TestPluginKeyFromATypedLine(t *testing.T) {
	m, _ := press(t, keyed(t), "t")
	renamed := m.renameID
	m, _ = press(t, m, "!")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyLeft})
	value, pos := m.input.Value(), m.input.Position()
	m = send(t, m, f2)
	if m.view != viewEmbed || m.pluginTab != "One" || m.asking != "" {
		t.Fatalf("view %d, plugin %q, line %q", m.view, m.pluginTab, m.asking)
	}
	if m, _ = press(t, m, "x", "enter"); m.input.Value() != value || m.view != viewEmbed {
		t.Fatalf("the keys reached the line: %q", m.input.Value())
	}
	m = send(t, m, f2)
	if m.view != viewBoard || m.pluginTab != "" || m.asking != "title" || m.input.Value() != value || m.input.Position() != pos || m.renameID != renamed {
		t.Fatalf("back: view %d, line %q %q at %d", m.view, m.asking, m.input.Value(), m.input.Position())
	}
	if m, cmd := press(t, m, "enter"); m.asking != "" || cmd == nil {
		t.Errorf("enter did not send the line: %q", m.asking)
	}
}

// From select mode, the detail and the schedules with a typed line, there and back finds them as
// they were, also by way of another plugin.
func TestPluginKeyPutsAside(t *testing.T) {
	for name, keys := range map[string][]string{
		"select": {"v", " ", "j", " "}, "detail": {"enter"}, "schedules": {"S", "n"}, "columns": {"C"},
	} {
		for _, way := range [][]tea.Msg{{f2, f2}, {f2, ctrlG, ctrlG, f2}} {
			m, _ := press(t, keyed(t), keys...)
			want := m
			m = send(t, m, way[0])
			if m.view != viewEmbed || m.pluginTab != "One" || m.asking != "" || m.selecting {
				t.Fatalf("%s: view %d, plugin %q", name, m.view, m.pluginTab)
			}
			m = send(t, m, way[1:]...)
			if m.view != want.view || m.asking != want.asking || m.selecting != want.selecting || len(m.ticked) != len(want.ticked) ||
				m.detailID != want.detailID || m.pluginTab != "" || m.back != (origin{}) {
				t.Errorf("%s, %d keys: view %d, line %q, %d ticks, plugin %q", name, len(way), m.view, m.asking, len(m.ticked), m.pluginTab)
			}
		}
	}
}

// Left another way, a tab, a pick or the end of its command, the plugin does not come back to what
// was put aside: that is closed, and no later key lands in it.
func TestPluginKeyAsideClosedWhenLeft(t *testing.T) {
	bracket := tea.KeyMsg{Type: tea.KeyCtrlCloseBracket}
	for name, keys := range map[string][]string{"line": {"t"}, "select": {"v", " "}, "schedules": {"S", "n"}} {
		for way, leave := range map[string]func(model) model{
			"[": func(m model) model { m, _ = press(t, send(t, m, bracket), "["); return m },
			"click": func(m model) model {
				return pressOn(t, m, headerHeight, "All")
			},
			"pick": func(m model) model {
				m.tasks[0].SeenAt = 1
				m, _ = press(t, send(t, m, ctrlBackslash), "enter")
				return m
			},
			"end": func(m model) model {
				s := m.session
				s.hangUp() // its end is heard once the command has left
				leftAlone(t, s)
				return send(t, m, embedEndMsg{s})
			},
		} {
			m, _ := press(t, keyed(t), keys...)
			value := m.input.Value()
			m = leave(send(t, m, f2))
			if m.view != viewBoard || m.pluginTab != "" || m.asking != "" || m.selecting || m.back != (origin{}) {
				t.Errorf("%s left by %s: view %d, plugin %q, line %q, selecting %v", name, way, m.view, m.pluginTab, m.asking, m.selecting)
			}
			if m, _ = press(t, m, "z"); m.input.Value() != value {
				t.Errorf("%s left by %s: a key landed in the line: %q", name, way, m.input.Value())
			}
		}
	}
}

// A box that waits for a key, and the switcher, are closed first: the question is not answered.
func TestPluginKeyClosesBoxes(t *testing.T) {
	ran := false
	for name, open := range map[string]func(model) model{
		"help": func(m model) model { m, _ = press(t, m, "?"); return m },
		"question": func(m model) model {
			m.note("Park", "Park it?  y / n", func() tea.Cmd { ran = true; return nil })
			return m
		},
		"wait":     func(m model) model { m.view = viewWaiting; return m },
		"picker":   func(m model) model { m, _ = press(t, m, "m"); return m },
		"switcher": func(m model) model { m, _ = press(t, m, "tab"); return m },
	} {
		m := send(t, open(keyed(t)), f2)
		if m.view != viewEmbed || m.pluginTab != "One" || ran {
			t.Errorf("%s: view %d, plugin %q, answered %v", name, m.view, m.pluginTab, ran)
		}
		if m = send(t, m, f2); m.view != viewBoard || m.pluginTab != "" {
			t.Errorf("%s: back gave view %d", name, m.view)
		}
	}
}

// A plugin that cannot start puts back at once what it had put aside.
func TestPluginKeyCannotStartOverALine(t *testing.T) {
	m, _ := press(t, keyed(t), "t")
	saved := shell
	shell = filepath.Join(t.TempDir(), "gone")
	t.Cleanup(func() { shell = saved })
	if m = send(t, m, f2); m.view != viewBoard || m.asking != "title" || !m.noticeAlarm || m.back != (origin{}) {
		t.Errorf("view %d, line %q, notice %q", m.view, m.asking, m.notice)
	}
}
