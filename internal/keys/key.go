// Package keys names what the keys of the board do, and says which keys do it.
package keys

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key is a key as the config names it: a character such as "a", a name such as "enter" or "f2", or a
// modifier and a key, such as "ctrl-g" or "shift-tab".
type Key string

// CtrlC always quits the board, whatever the config says.
const CtrlC Key = "ctrl-c"

// ctrlTab is a key only tmux tells from tab.
const ctrlTab Key = "ctrl-tab"

// named are the keys that go by a name, but the function keys.
var named = map[Key]bool{
	"enter": true, "esc": true, "tab": true, "shift-tab": true, ctrlTab: true, "space": true, "backspace": true,
	"delete": true, "insert": true, "pgup": true, "pgdown": true, "ctrl-pgup": true, "ctrl-pgdown": true,
}

func init() {
	for _, name := range []Key{"up", "down", "left", "right", "home", "end"} {
		named[name], named["shift-"+name], named["ctrl-"+name] = true, true, true
	}
}

var (
	function = regexp.MustCompile(`^f([1-9]|1[0-2])$`)
	control  = regexp.MustCompile(`^ctrl-[a-z\]\\^_]$`)
)

// same are the ctrl- keys a terminal sends as another key.
var same = map[Key]string{"ctrl-h": "backspace", "ctrl-i": "tab", "ctrl-j": "enter", "ctrl-m": "enter", "ctrl-[": "esc"}

// Parse reads the name of a key.
func Parse(name string) (Key, error) {
	k := Key(name)
	if k == "pgdn" { // as the board draws it
		k = "pgdown"
	}
	r, size := utf8.DecodeRuneInString(name)
	switch {
	case k == CtrlC:
		return "", fmt.Errorf("%q always quits the board", name)
	case same[k] != "":
		return "", fmt.Errorf("%q is %s to a terminal", name, same[k])
	case size == len(name) && r != utf8.RuneError && unicode.IsPrint(r) && r != ' ':
	case named[k], function.MatchString(name), control.MatchString(name):
	default:
		return "", fmt.Errorf("%q is not a key: a character, ctrl- and a letter, f1 to f12, or a name such as enter, esc, tab, space, up or pgdown", name)
	}
	return k, nil
}

// Chord is whether the key is never text: f1 to f12, or ctrl- and a character. Such a key can be taken
// from a session, or while a line is typed.
func (k Key) Chord() bool {
	return function.MatchString(string(k)) || control.MatchString(string(k))
}

// Label is the key as the board draws it.
func (k Key) Label() string {
	if k == "pgdown" {
		return "pgdn"
	}
	return string(k)
}

// Prose is the key as a sentence names it: Ctrl-], F2.
func (k Key) Prose() string {
	if k.Chord() || k == ctrlTab {
		return strings.ToUpper(string(k[:1])) + string(k[1:])
	}
	return k.Label()
}

// Tmux is the name tmux gives a chord: C-], F2.
func (k Key) Tmux() string {
	if k == ctrlTab {
		return "C-Tab"
	}
	if char, ok := strings.CutPrefix(string(k), "ctrl-"); ok {
		return "C-" + char
	}
	return strings.ToUpper(string(k))
}

// functionCodes are the numbers of f1 to f12 in the sequences of a terminal.
var functionCodes = []int{11, 12, 13, 14, 15, 17, 18, 19, 20, 21, 23, 24}

// number is n for the function key fn, 0 for another key.
func (k Key) number() int {
	if !function.MatchString(string(k)) {
		return 0
	}
	n := 0
	fmt.Sscanf(string(k), "f%d", &n)
	return n
}

// Bytes is what a terminal sends for a chord, in its plainest form.
func (k Key) Bytes() []byte {
	switch n := k.number(); {
	case n >= 1 && n <= 4:
		return []byte("\x1bO" + string(rune('P'+n-1)))
	case n > 4:
		return fmt.Appendf(nil, "\x1b[%d~", functionCodes[n-1])
	}
	return []byte{strings.ToUpper(string(k))[len(k)-1] & 0x1f}
}

// The modifiers of a key in the sequences of the kitty keyboard protocol, with caps or num lock too:
// none, ctrl, and ctrl with or without shift. A press may name its event type.
const (
	bare      = `(1|65|129|193)(:1)?`
	ctrl      = `(5|69|133|197)(:1)?`
	ctrlShift = `(5|6|69|70|133|134|197|198)(:1)?`
)

// pattern matches what a terminal may send for a chord: its plain form, the one of the kitty keyboard
// protocol, or that of xterm's modifyOtherKeys.
func (k Key) pattern() string {
	plain := regexp.QuoteMeta(string(k.Bytes()))
	if n := k.number(); n > 0 {
		forms := fmt.Sprintf(`%s|\x1b\[%d(;%s)?~`, plain, functionCodes[n-1], bare)
		if n <= 4 && n != 3 { // kitty sends f3 as a number: its letter is an answer about the cursor
			forms += fmt.Sprintf(`|\x1b\[(1;%s)?%c`, bare, 'P'+n-1)
		}
		return forms
	}
	char := k[len(k)-1]
	code, mods := fmt.Sprint(char), ctrl
	// ^ and _ are typed with shift on the layouts that have them on 6 and -.
	if base := map[byte]byte{'^': '6', '_': '-'}[char]; base != 0 {
		code, mods = fmt.Sprintf(`(%d|%d(:%d)?)`, char, base, char), ctrlShift
	}
	return fmt.Sprintf(`%s|\x1b\[%s;%su|\x1b\[27;[56];%d~`, plain, code, mods, char)
}

// Pattern matches any of the chords in what a terminal sends. It matches nothing without one.
func Pattern(chords []Key) *regexp.Regexp {
	var forms []string
	for _, k := range chords {
		forms = append(forms, k.pattern())
	}
	if len(forms) == 0 {
		return regexp.MustCompile(`[^\x00-\x{10FFFF}]`)
	}
	return regexp.MustCompile(strings.Join(forms, "|"))
}

// labels joins the labels of keys: "esc or q".
func labels(ks []Key) string {
	var out []string
	for _, k := range ks {
		out = append(out, k.Label())
	}
	return strings.Join(out, " or ")
}

func has(ks []Key, k Key) bool { return slices.Contains(ks, k) }
