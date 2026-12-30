package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/keys"
)

// keyOf is a key press as the config names it. Empty for text, such as a paste, and for a key with alt.
func keyOf(msg tea.KeyMsg) keys.Key {
	switch {
	case msg.Alt || msg.Paste:
		return ""
	case msg.Type == tea.KeySpace || msg.Type == tea.KeyRunes && string(msg.Runes) == " ":
		return "space"
	case msg.Type == tea.KeyRunes && len(msg.Runes) == 1:
		return keys.Key(msg.Runes)
	case msg.Type == tea.KeyRunes:
		return ""
	}
	return keys.Key(strings.ReplaceAll(msg.Type.String(), "+", "-"))
}

// keyTypes are the keys that are no text, by the name the config gives them.
var keyTypes = func() map[keys.Key]tea.KeyType {
	out := map[keys.Key]tea.KeyType{}
	for t := tea.KeyF20; t <= tea.KeyBackspace; t++ {
		if t != tea.KeyRunes && t != tea.KeySpace && t.String() != "" {
			out[keyOf(tea.KeyMsg{Type: t})] = t
		}
	}
	return out
}()

// pressOf is the press of a key, for a click on its hint.
func pressOf(k keys.Key) tea.KeyMsg {
	if k == "space" {
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	}
	if t, ok := keyTypes[k]; ok {
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

// place is the view whose keys count now.
func (m model) place() keys.View {
	switch m.view {
	case viewDetail:
		return keys.OnTask
	case viewPick, viewProfile:
		return keys.OnPick
	case viewNote:
		return keys.OnQuestion
	case viewSchedules:
		return keys.OnSchedules
	case viewReview:
		return keys.OnReview
	case viewTeam:
		return keys.OnTeam
	case viewColumns:
		return keys.OnColumns
	case viewWaiting:
		return keys.OnWaiting
	case viewSwitch:
		return keys.OnRecent
	case viewEmbed:
		return keys.InSession
	}
	switch {
	case m.selecting:
		return keys.OnSelect
	case m.pluginTab != "":
		return keys.OnPlugin
	}
	return keys.OnTable
}

// action is what a key does in the view shown.
func (m model) action(k keys.Key) keys.Action {
	if m.view == viewDetail && m.linking {
		if a := m.keymap.Do(keys.OnLink, k); a != "" {
			return a
		}
	}
	return m.keymap.Do(m.place(), k)
}

// leave closes what is open over the board by one level, the way its key does, whichever key that is.
func (m model) leave() (tea.Model, tea.Cmd) {
	a := keys.Back
	if m.view == viewDetail && m.linking || m.view == viewBoard {
		a = keys.Clear
	}
	return m.do(tea.KeyMsg{Type: tea.KeyEsc}, a)
}

// hint is a key shown in the header or under a frame, with what it does: one action, or two that go
// together, such as the previous and the next tab, with what parts their keys.
type hint struct {
	does    string
	actions []keys.Action
	between string
}

func h(a keys.Action, does string) hint { return hint{does: does, actions: []keys.Action{a}} }

// drawnHint is a hint as it shows: with the keys of the config.
type drawnHint struct {
	keys    []keys.Key
	between string
	key     string // <a>, in its column
	does    string
}

// text is the hint as one piece of text.
func (d drawnHint) text() string { return d.key + d.does }

// press is the key press a click does, this many cells into the hint: of two keys, the first one up to
// what parts them.
func (d drawnHint) press(in int) tea.KeyMsg {
	if len(d.keys) > 1 && in >= 1+lipgloss.Width(d.keys[0].Label()+d.between) {
		return pressOf(d.keys[1])
	}
	return pressOf(d.keys[0])
}

// draw is the hint with the keys of the config; ok is false when they are none. The key fills cells,
// and what it does room more cells, 0 for no limit.
func (m model) draw(shown hint, cells, room int) (_ drawnHint, ok bool) {
	d := drawnHint{between: shown.between, does: shown.does}
	var names []string
	for _, a := range shown.actions {
		if ks := m.keymap.Of(a); len(ks) > 0 {
			d.keys, names = append(d.keys, ks[0]), append(names, ks[0].Label())
		}
	}
	if len(names) == 0 {
		return d, false
	}
	d.key = fmt.Sprintf("%-*s", cells, "<"+strings.Join(names, shown.between)+">")
	if !strings.HasSuffix(d.key, " ") {
		d.key += " "
	}
	if room > 0 {
		d.does = clipEnd(d.does, max(1, cells+room-lipgloss.Width(d.key)-1))
	}
	return d, true
}

// drawHints draws the hints of the header, in their columns, those without a key left out.
func (m model) drawHints(columns [][]hint) [][]drawnHint {
	var out [][]drawnHint
	for n, column := range columns {
		room := hintWidth - hintKeyWidth
		if n == len(columns)-1 { // nothing follows it but the logo
			room = 0
		}
		var drawn []drawnHint
		for _, one := range column {
			if d, ok := m.draw(one, hintKeyWidth, room); ok {
				drawn = append(drawn, d)
			}
		}
		out = append(out, drawn)
	}
	return out
}

// yesNo ends a question with the keys that answer it.
func (m model) yesNo() string { return "  " + m.keymap.Text("{yes} / {no}") }
