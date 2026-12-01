package transcript

import (
	"os"
	"strings"
	"testing"
)

func TestReadTitles(t *testing.T) {
	path := write(t,
		user("fix the login"),
		obj{"type": "ai-title", "aiTitle": "Fix login", "sessionId": "s1"},
		obj{"type": "custom-title", "customTitle": "  login\tbug ", "sessionId": "s1"},
		obj{"type": "ai-title", "aiTitle": "Fix the login redirect", "sessionId": "s1"},
		`{"type":"ai-title","aiTitle":`, // a line cut short
		obj{"type": "summary", "summary": "not a title"},
	)
	got, next := ReadTitles(path, -1)
	// The latest of each kind: one /rename set stays, whatever the model writes after it.
	if got != (Titles{AI: "Fix the login redirect", Custom: "login bug"}) {
		t.Errorf("titles = %+v", got)
	}
	info, _ := os.Stat(path)
	if next != info.Size() {
		t.Errorf("next = %d, size %d", next, info.Size())
	}

	// Next time it reads only what came since, up to the last whole line.
	fh, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	fh.WriteString(`{"type":"ai-title","aiTitle":"Newer"}` + "\n" + `{"type":"custom-title","customTitle":"Half`)
	fh.Close()
	got, again := ReadTitles(path, next)
	if got != (Titles{AI: "Newer"}) || again <= next {
		t.Errorf("then %+v, next %d", got, again)
	}
	if got, _ := ReadTitles(path, again); got != (Titles{}) {
		t.Errorf("the half line counted: %+v", got)
	}

	// A transcript seen for the first time is read from near its end.
	old := titleScan
	titleScan = 64
	defer func() { titleScan = old }()
	long := write(t, obj{"type": "custom-title", "customTitle": "Long ago"}, strings.Repeat("x", 200),
		obj{"type": "ai-title", "aiTitle": "Late"})
	if got, _ := ReadTitles(long, -1); got != (Titles{AI: "Late"}) {
		t.Errorf("from the end: %+v", got)
	}
	if got, next := ReadTitles("/no/such.jsonl", -1); got != (Titles{}) || next != -1 {
		t.Errorf("missing: %+v %d", got, next)
	}
}
