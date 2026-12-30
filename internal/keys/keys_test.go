package keys

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, name := range []string{"a", "A", "?", "[", "ö", "-", "enter", "esc", "space", "shift-tab", "up", "shift-down",
		"ctrl-home", "f1", "f12", "ctrl-g", "ctrl-q", "ctrl-]", `ctrl-\`, "ctrl-^", "ctrl-_"} {
		if k, err := Parse(name); err != nil || string(k) != name {
			t.Errorf("Parse(%q) = %q, %v", name, k, err)
		}
	}
	if k, err := Parse("pgdn"); err != nil || k != "pgdown" {
		t.Errorf("Parse(pgdn) = %q, %v", k, err)
	}
	for name, want := range map[string]string{
		"": "is not a key", " ": "is not a key", "ab": "is not a key", "f13": "is not a key", "f0": "is not a key",
		"ctrl-A": "is not a key", "Ctrl-g": "is not a key", "ctrl+g": "is not a key", "alt-x": "is not a key",
		"\x1d": "is not a key", "ctrl-c": "always quits", "ctrl-i": "is tab to a terminal", "ctrl-[": "is esc to a terminal",
	} {
		if k, err := Parse(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %q, %v, want an error with %q", name, k, err, want)
		}
	}
}

func TestTheDefaultKeysNeverCollide(t *testing.T) {
	if err := (Map{}).conflict(); err != nil {
		t.Error(err)
	}
	seen := map[Action]bool{}
	for _, b := range Bindings {
		if seen[b.Action] || b.Does == "" || len(b.views) == 0 || len(b.Keys) == 0 {
			t.Errorf("binding %+v is listed twice or lacks something", b)
		}
		seen[b.Action] = true
		for _, k := range b.Keys {
			if _, err := Parse(string(k)); err != nil {
				t.Errorf("%s: %v", b.Action, err)
			}
		}
	}
}

func TestRead(t *testing.T) {
	m, err := Read(map[string][]string{"attach": {"e", "e"}, "detach": {"ctrl-q"}, "open": {"i", "enter"}, "pin": nil})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		view View
		key  Key
		want Action
	}{
		{OnTable, "e", Attach}, {OnTable, "a", ""}, {OnTable, "i", Open}, {OnTable, "enter", Open}, {OnTable, "P", ""},
		{OnTable, "j", Down}, {OnTable, "ctrl-q", QuitAnywhere}, {InSession, "ctrl-q", Detach}, {InSession, "ctrl-]", ""},
		{OnPlugin, "i", Attach}, {OnRecent, "e", Choose}, {OnRecent, "tab", Down}, {OnRecent, `ctrl-\`, Back},
		{OnTask, "q", Back}, {OnTeam, "w", Back}, {OnSelect, "space", Tick}, {OnColumns, "C", Back},
	} {
		if got := m.Do(c.view, c.key); got != c.want {
			t.Errorf("%s in %s = %q, want %q", c.key, c.view, got, c.want)
		}
	}
	if got := m.Of(Attach); !slices.Equal(got, []Key{"e"}) {
		t.Errorf("attach = %q", got)
	}
	if m.Owner("e") != Attach || m.Owner("r") != "" {
		t.Errorf("owners: e %q, r %q", m.Owner("e"), m.Owner("r"))
	}
}

// A mistake names the action of the config it is about.
func TestReadErrors(t *testing.T) {
	for _, c := range []struct {
		config       map[string][]string
		action, want string
	}{
		{map[string][]string{"atach": {"e"}}, "atach", `"atach" is not an action`},
		{map[string][]string{"attach": {"ctrl+e"}}, "attach", `attach: "ctrl+e" is not a key`},
		{map[string][]string{"attach": {"r"}}, "attach", `"r" is the key of both attach and reply in the table`},
		{map[string][]string{"reply": {"a"}}, "reply", `"a" is the key of both reply and attach in the table`},
		{map[string][]string{"attach": {"e"}, "reply": {"e"}}, "reply", `"e" is the key of both reply and attach`},
		{map[string][]string{"detach": {`ctrl-\`}}, "detach", "in a session"},
		{map[string][]string{"recent_anywhere": {"ctrl-d"}}, "recent_anywhere", "in an open task"},
		{map[string][]string{"detach": {"q"}}, "detach", `detach cannot have the key "q"`},
		{map[string][]string{"detach": {"ctrl-tab"}}, "detach", "cannot have the key"},
		{map[string][]string{"attach": {"ctrl-tab"}}, "attach", "cannot tell it from tab"},
		{map[string][]string{"detach": {}}, "detach", "detach needs a key"},
		{map[string][]string{"back": {}}, "back", "back needs a key"},
	} {
		_, err := Read(c.config)
		var mistake *Error
		if !errors.As(err, &mistake) || mistake.Action != c.action || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: error %v, want one about %s with %q", c.config, err, c.action, c.want)
		}
	}
	// The same key may do two things in two views, and one thing under two names in one view.
	for _, config := range []map[string][]string{
		{"attach": {"a", "enter"}, "open": {"i"}}, {"detach": {"ctrl-q"}}, {"team": {"q"}, "ask": {"w"}},
		{"last_task": {"ctrl-tab"}}, {"detach": {`ctrl-\`}, "recent_anywhere": {"ctrl-]"}},
	} {
		if _, err := Read(config); err != nil {
			t.Errorf("%v: %v", config, err)
		}
	}
}

func TestPattern(t *testing.T) {
	for _, c := range []struct {
		key      Key
		yes, not []string
	}{
		{"ctrl-]", []string{"\x1d", "\x1b[93;5u", "\x1b[93;5:1u", "\x1b[93;69u", "\x1b[27;5;93~"}, []string{"]", "\x1b[93;6u", "\x1b[93;5:3u", "\x11"}},
		{"ctrl-q", []string{"\x11", "\x1b[113;5u", "\x1b[113;133:1u", "\x1b[27;5;113~"}, []string{"q", "Q", "\x1d", "\x1b[113;1u", "\x1b[113;5:3u"}},
		{"ctrl-^", []string{"\x1e", "\x1b[94;5u", "\x1b[54;6u", "\x1b[54:94;6u", "\x1b[27;6;94~"}, []string{"^", "6", "\x1b[54;2u"}},
		{"f1", []string{"\x1bOP", "\x1b[11~", "\x1b[P", "\x1b[1;1P", "\x1b[1;129:1P"}, []string{"\x1bOQ", "\x1b[1;2P", "\x1b[1;1:3P"}},
		{"f3", []string{"\x1bOR", "\x1b[13~", "\x1b[13;65~"}, []string{"\x1b[1;1R", "\x1b[R"}},
		{"f5", []string{"\x1b[15~", "\x1b[15;1:1~"}, []string{"\x1b[15;5~", "\x1b[17~"}},
	} {
		p := Pattern([]Key{c.key})
		for _, in := range c.yes {
			if loc := p.FindStringIndex("é" + in + "x"); loc == nil || loc[0] != 2 || loc[1] != 2+len(in) {
				t.Errorf("%s: %q matched at %v", c.key, in, loc)
			}
		}
		for _, in := range c.not {
			if p.MatchString(in) {
				t.Errorf("%s matched %q", c.key, in)
			}
		}
		if !p.Match(c.key.Bytes()) {
			t.Errorf("%s does not match its own bytes %q", c.key, c.key.Bytes())
		}
	}
	if Pattern(nil).MatchString("a\x1d") {
		t.Error("the pattern of no key matched")
	}
}

func TestNames(t *testing.T) {
	for _, c := range []struct {
		key                Key
		label, prose, tmux string
	}{
		{"ctrl-]", "ctrl-]", "Ctrl-]", "C-]"}, {"f2", "f2", "F2", "F2"}, {"ctrl-tab", "ctrl-tab", "Ctrl-tab", "C-Tab"},
	} {
		if c.key.Label() != c.label || c.key.Prose() != c.prose || c.key.Tmux() != c.tmux {
			t.Errorf("%s = %q, %q, %q", c.key, c.key.Label(), c.key.Prose(), c.key.Tmux())
		}
	}
	if k := Key("pgdown"); k.Label() != "pgdn" || Key("a").Prose() != "a" {
		t.Errorf("pgdown = %q, a = %q", k.Label(), Key("a").Prose())
	}
}

func TestTextAndSheet(t *testing.T) {
	m, err := Read(map[string][]string{"detach": {"ctrl-q"}, "down": {"n", "down"}, "new": {"N"}, "up": {"e"}, "pin": {}})
	if err != nil {
		t.Fatal(err)
	}
	text := "{down} / {up}{arrows}: {Detach} or {detach}, {back*}, {nothing}"
	if got := (Map{}).Text(text); got != "j / k, arrows: Ctrl-] or ctrl-], esc or q, {nothing}" {
		t.Errorf("Text = %q", got)
	}
	if got := m.Text(text); got != "n / e: Ctrl-q or ctrl-q, esc or q, {nothing}" {
		t.Errorf("Text = %q", got)
	}
	sheet := "{pin}\tpin it\n\tto the top\n{detach}\tleave\n\tthe session\nplain {pin}"
	if got := (Map{}).Sheet(8, sheet); got != "P       pin it\n        to the top\nctrl-]  leave\n        the session\nplain P" {
		t.Errorf("Sheet = %q", got)
	}
	if got := m.Sheet(6, sheet); got != "ctrl-q  leave\n      the session\nplain (no key)" {
		t.Errorf("Sheet = %q", got)
	}
}
