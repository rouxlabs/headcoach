package tmux

import (
	"strings"
	"unicode"
)

// Plain is text without the control characters a terminal acts on, such as the escape that starts a
// sequence able to move the cursor, end a bracketed paste or set the clipboard. Newlines and tabs stay.
func Plain(text string) string {
	if !strings.ContainsFunc(text, control) {
		return text
	}
	return strings.Map(func(r rune) rune {
		if control(r) {
			return -1
		}
		return r
	}, text)
}

func control(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }
