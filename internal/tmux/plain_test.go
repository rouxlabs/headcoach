package tmux

import "testing"

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"fix it":                               "fix it",
		"two\nlines\tand a tab":                "two\nlines\tand a tab",
		"\x1b]52;c;aGk=\x07\x1b[2Kdone":        "]52;c;aGk=[2Kdone",
		"first\x1b[201~\rsecond":               "first[201~second",
		"c1 \u009b31m csi, del \x7f, nul \x00": "c1 31m csi, del , nul ",
		"日本語 ✓":                                "日本語 ✓",
	} {
		if got := Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}
