package transcript

import (
	"reflect"
	"testing"
)

func TestSpeakable(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Done.", "Done."},
		{"Two tasks wait on you", "Two tasks wait on you."},
		{"## Status\n\n**Fix login** is in `Review`: pushed, PR #12 open", "Status. Fix login is in Review: pushed, PR #12 open."},
		{"- one\n- two, and *three*\n\n1. four", "one. two, and three. four."},
		{"Short version.\n\n<details>\n<summary>Long</summary>\n\nAll the **detail** here.\n\n</details>\n\nAfter.", "Short version. After."},
		{"Short.\n<DETAILS>never closed\n\nmore", "Short."},
		{"Run it:\n\n```sh\nmake check\n```\n\nThen wait.", "Run it: Then wait."},
		{"See [the PR](https://github.com/acme/app/pull/12) and https://example.com/x.", "See the PR and."},
		{"Task 1a2b3c4d (\"Fix login\") is done, commit 9f8e7d6c5b.", "Task (\"Fix login\") is done, commit."},
		{"Session 0f3c2a1b-7d6e-4c5b-9a8f-1e2d3c4b5a69 ended.", "Session ended."},
		{"A decade of 2026 bugs, 1234567 lines.", "A decade of 2026 bugs, 1234567 lines."},
		{"| task | state |\n|---|---|\n| login | done |", "task. state. login. done."},
		{"<details>only the long version</details>", ""},
		{"Line one\nline two", "Line one line two."},
		{"Use the `<details>` tag for the long version. Then stop.", "Use the <details> tag for the long version. Then stop."},
		{"AT&amp;T and snake\\_case, `a\\_b` &#33;", "AT&T and snake_case, a\\_b!"},
		{"Done.\n  <details>\n\nlong\n\n  </details>", "Done."},
		{"Two tasks run. <details>The long version, **all** of it.</details> Ask for more.", "Two tasks run. Ask for more."},
		{"I put it in <details> for you.", "I put it in for you."},
	} {
		if got := Speakable(c.in); got != c.want {
			t.Errorf("Speakable(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestPieces(t *testing.T) {
	for _, c := range []struct {
		line string
		want []Piece
	}{
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"On it."},{"type":"tool_use","name":"Bash","input":{}}]}}`,
			[]Piece{{Kind: "text", Text: "On it."}, {Kind: "tool"}}},
		{`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"  "}]}}`, nil},
		{`{"type":"user","message":{"content":"[voice] how are we doing"}}`, []Piece{{Kind: "user", Text: "[voice] how are we doing"}}},
		{`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`, []Piece{{Kind: "user", Text: "[Request interrupted by user]"}}},
		{`{"type":"user","message":{"content":[{"type":"tool_result","content":"ok"}]}}`, nil},
		{`{"type":"user","isMeta":true,"message":{"content":"skill text"}}`, nil},
		{`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"sub-agent"}]}}`, nil},
		{`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"[voice] and now?"}}`, []Piece{{Kind: "queued", Text: "[voice] and now?"}}},
		{`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","isMeta":true,"prompt":"a sub-agent's report"}}`, nil},
		{`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-01T00:00:00.000Z","content":"[voice] status"}`, []Piece{{Kind: "enqueued", Text: "[voice] status"}}},
		{`{"type":"queue-operation","operation":"remove","timestamp":"2026-01-01T00:00:00.000Z"}`, nil},
		{`not json`, nil},
	} {
		if got := Pieces([]byte(c.line)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Pieces(%s) = %#v, want %#v", c.line, got, c.want)
		}
	}
}

func TestAVoiceTurnIsYoursMarkedAsVoice(t *testing.T) {
	got := turnsOf([]byte(`{"type":"user","message":{"content":"[voice] how are we doing"}}`))
	want := []Turn{{Who: "you", Text: "how are we doing", Voice: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
	queued := turnsOf([]byte(`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"[voice] and now?"}}`))
	if !reflect.DeepEqual(queued, []Turn{{Who: "you", Text: "and now?", Voice: true}}) {
		t.Errorf("queued = %#v", queued)
	}
}
