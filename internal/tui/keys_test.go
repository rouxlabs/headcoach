package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rouxlabs/headcoach/internal/keys"
)

func defaultHelp() string { return keys.Map{}.Sheet(helpWidth, help) }

// rebound is a key map with some keys of its own.
func rebound(t *testing.T, set map[string][]string) keys.Map {
	t.Helper()
	m, err := keys.Read(set)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A key is named the way the config does, and a click on its hint presses the same one.
func TestKeyNamesGoBothWays(t *testing.T) {
	for _, b := range keys.Bindings {
		for _, k := range b.Keys {
			if got := keyOf(pressOf(k)); got != k && k != "ctrl-tab" { // the board never gets that one
				t.Errorf("%s: %q reads back as %q", b.Action, k, got)
			}
		}
	}
	for want, msg := range map[keys.Key]tea.KeyMsg{
		"a": {Type: tea.KeyRunes, Runes: []rune("a")}, "+": {Type: tea.KeyRunes, Runes: []rune("+")},
		"space": {Type: tea.KeyRunes, Runes: []rune(" ")}, "f5": {Type: tea.KeyF5}, "ctrl-pgdown": {Type: tea.KeyCtrlPgDown},
		"": {Type: tea.KeyRunes, Runes: []rune("a"), Alt: true},
	} {
		if got := keyOf(msg); got != want {
			t.Errorf("%+v is %q, want %q", msg, got, want)
		}
	}
	for _, msg := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune("q"), Paste: true}, {Type: tea.KeyRunes, Runes: []rune("esc")}} {
		if got := keyOf(msg); got != "" {
			t.Errorf("text %+v is the key %q", msg, got)
		}
	}
}

// Every text of the board that names a key takes it from the key map: none is left with an unknown name.
func TestTheHelpsNameKnownActions(t *testing.T) {
	for name, sheet := range map[string]string{"help": help, "welcome": welcome, "columns": columnsHelp, "review": reviewHelp,
		"schedules": scheduleHelp, "team": teamHelp, "switcher": switchHelp} {
		if got := (keys.Map{}).Sheet(helpWidth, sheet); strings.ContainsAny(got, "{}") {
			t.Errorf("%s keeps a brace:\n%s", name, got)
		}
	}
	shown := defaultHelp()
	for _, line := range []string{
		"j / k, arrows   move the cursor",
		"a               attach: enter the session in this terminal, Ctrl-] comes back; a sub-agent enters",
		"                number enters one; Ctrl-\\ opens them in every view, a session or a plugin in the",
		"[ / ]           previous or next tab, with two profiles or more in the config: All, then one per",
		"< = >           previous track, play or pause, next track of Spotify, with spotify = true in the config;",
	} {
		if !strings.Contains(shown, line+"\n") {
			t.Errorf("the help lacks %q:\n%s", line, shown)
		}
	}
}

// A key of the config does the action in place of the default one, and the board shows it.
func TestKeysOfTheConfig(t *testing.T) {
	m := loaded(t, nil, task("run00001", "running", 1), task("run00002", "running", 2))
	m.keymap = rebound(t, map[string][]string{"down": {"n"}, "new": {"N"}, "filter": {"f5"}, "help": {"H"}, "order": {}, "back": {"ctrl-x"},
		"select": {"V"}, "tick": {"t"}, "delete": {"D"}, "yes": {"o"}, "quit_anywhere": {"f10"}})
	m.width, m.height = 180, 40

	if m, _ = press(t, m, "j"); m.cursor != 0 {
		t.Error("j still moves the cursor")
	}
	if m, _ = press(t, m, "n"); m.cursor != 1 || m.asking != "" {
		t.Errorf("n: cursor %d, asking %q", m.cursor, m.asking)
	}
	header := strings.Join(m.header(), "\n")
	for _, want := range []string{"<N>     new", "<f5>    filter", "<H>     help", "<D>     delete"} {
		if !strings.Contains(escapes.ReplaceAllString(header, ""), want) {
			t.Errorf("the header lacks %q:\n%s", want, header)
		}
	}
	if strings.Contains(header, "order") {
		t.Errorf("the header shows an action without a key:\n%s", header)
	}

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyF5})
	if m = next.(model); m.asking != "filter" {
		t.Fatalf("f5 asks for %q", m.asking)
	}
	m, _ = press(t, m, "n", "esc") // text there, and the line closes with escape whatever the config says
	if m.asking != "" {
		t.Error("escape did not close the line")
	}

	m, _ = press(t, m, "H")
	if m.view != viewNote || !strings.Contains(m.noteText, "\nN               new task") || strings.Contains(m.noteText, "by idle time") {
		t.Errorf("the help does not show the keys of the config:\n%s", m.noteText)
	}
	m, _ = press(t, m, "z") // any key closes a note

	m, _ = press(t, m, "V", "t", "D")
	if m.view != viewNote || !strings.HasSuffix(m.noteText, "?  o / n") && !strings.HasSuffix(m.noteText, "running.  o / n") {
		t.Fatalf("view %d, the question is %q", m.view, m.noteText)
	}
	if m, _ = press(t, m, "y"); m.view != viewNote {
		t.Error("y answered in place of o")
	}
	if m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlX}); m.view != viewBoard {
		t.Error("ctrl-x did not close the question")
	}

	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlQ}); cmd != nil {
		t.Error("ctrl-q still quits")
	}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyF10}, {Type: tea.KeyCtrlC}} {
		if _, cmd := m.Update(k); cmd == nil {
			t.Errorf("%s does not quit", k)
		}
	}
}

// What the board closes by itself, before it shows something else, needs no key: not the default one.
func TestTheBoardClosesViewsWhateverTheirKey(t *testing.T) {
	m := loaded(t, nil, seenTasks()...)
	m.keymap = rebound(t, map[string][]string{"back": {"ctrl-x"}, "clear": {"f9"}, "recent_anywhere": {"f8"}})
	f8 := tea.KeyMsg{Type: tea.KeyF8}
	m.note("Help", "text", nil)
	if m = send(t, m, f8); m.view != viewSwitch || m.switchBack != viewBoard {
		t.Fatalf("f8 over a note: view %d over %d", m.view, m.switchBack)
	}
	if m = send(t, m, f8); m.view != viewBoard {
		t.Errorf("f8 did not close the switcher: view %d", m.view)
	}
	if m = send(t, m, ctrlBackslash); m.view != viewBoard {
		t.Errorf("the default key still opens view %d", m.view)
	}
	m, _ = press(t, m, "v")
	if closed, _ := m.closeToTable(); closed.selecting {
		t.Error("select mode stayed open")
	}
}

// The key that leaves a session in the frame is that of the config, and the default one goes in.
func TestDetachInTheFrame(t *testing.T) {
	keymap := rebound(t, map[string][]string{"detach": {"ctrl-q", "f4"}})
	for _, leave := range []tea.KeyMsg{{Type: tea.KeyCtrlQ}, {Type: tea.KeyF4}} {
		m, s, f := embeddedModel(t, 120, 24)
		m.keymap = keymap
		m = send(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
		f.typed(t, "\x1d")
		lines := strings.Split(m.View(), "\n")
		if bottom := plainText(lines[len(lines)-1]); m.view != viewEmbed || !strings.Contains(bottom, "<ctrl-q> back to the board") {
			t.Errorf("view %d, the bottom line is %q", m.view, bottom)
		}
		if m = send(t, m, leave); m.view != viewBoard || !s.hungUp.Load() {
			t.Errorf("%s did not leave the session", leave)
		}
	}
	m, _, _ := embeddedModel(t, 120, 24)
	m.keymap, m.mouseOn = keymap, true
	if m = pressOn(t, m, 23, "<ctrl-q>"); m.view != viewBoard {
		t.Error("a click on the hint did not leave the session")
	}
}

// A key two hints wide is clicked on the half that names it, however long the names are.
func TestAClickOnAPairOfKeys(t *testing.T) {
	m := newModel(nil)
	m.keymap = rebound(t, map[string][]string{"previous_tab": {"ctrl-left"}, "next_tab": {"ctrl-right"}})
	d, ok := m.draw(tabsHint, hintKeyWidth, 0)
	if !ok || d.text() != "<ctrl-left ctrl-right> tabs" {
		t.Fatalf("drawn as %q", d.text())
	}
	if first, last := d.press(9), d.press(12); first.Type != tea.KeyCtrlLeft || last.Type != tea.KeyCtrlRight {
		t.Errorf("clicks press %s and %s", first, last)
	}
	if d, _ := m.draw(h(keys.PreviousTab, "a long label"), hintKeyWidth, 10); len([]rune(d.text())) > hintWidth-1 {
		t.Errorf("%q runs into the next column", d.text())
	}
	m.keymap = rebound(t, map[string][]string{"previous_tab": {}, "next_tab": {}})
	if _, ok := m.draw(tabsHint, hintKeyWidth, 0); ok {
		t.Error("a hint without a key is drawn")
	}
}

// The open task scrolls with the keys of the config.
func TestScrollKeysOfAnOpenTask(t *testing.T) {
	m := newModel(nil)
	m.keymap = rebound(t, map[string][]string{"down": {"z"}, "page_down": {"f6"}, "bottom": {"E"}})
	m.view, m.detail.Height = viewDetail, 10
	m.detail.SetContent(strings.Repeat("line\n", 100))
	for _, step := range []struct {
		key  tea.KeyMsg
		want int
	}{{pressOf("z"), 1}, {pressOf("j"), 1}, {pressOf("f6"), 11}, {pressOf("space"), 11}, {pressOf("k"), 10}, {pressOf("d"), 15},
		{pressOf("u"), 10}, {pressOf("f"), 20}, {pressOf("b"), 10}, {pressOf("E"), 91}, {pressOf("g"), 0}} {
		if m = send(t, m, step.key); m.detail.YOffset != step.want {
			t.Errorf("%s scrolls to %d, want %d", step.key, m.detail.YOffset, step.want)
		}
	}
}
