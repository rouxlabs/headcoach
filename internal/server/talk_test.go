package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/herdr"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/transcript"
)

// heard is an event of the talk stream, its data decoded.
type heard struct {
	Name    string
	Text    string
	TurnEnd bool
	State   string
	Ask     string
	Talk    string
}

// heardSince returns the events after a cursor, and the cursor of the last one.
func (f *fixture) heardSince(cursor string) ([]heard, string) {
	f.t.Helper()
	seq, err := f.srv.talk.after(cursor)
	if err != nil {
		f.t.Fatal(err)
	}
	events, _ := f.srv.talk.next(seq)
	cursor = f.srv.talk.cursor(seq)
	var out []heard
	for _, ev := range events {
		var data struct {
			Text    string `json:"text"`
			TurnEnd bool   `json:"turn_end"`
			State   string `json:"state"`
			Ask     string `json:"ask"`
			Talk    string `json:"talk"`
			At      int64  `json:"at"`
		}
		if err := json.Unmarshal(ev.data, &data); err != nil {
			f.t.Fatal(err)
		}
		if ev.name != "state" && data.At == 0 {
			f.t.Errorf("a %s has no time: %s", ev.name, ev.data)
		}
		out = append(out, heard{ev.name, data.Text, data.TurnEnd, data.State, data.Ask, data.Talk})
		cursor = f.srv.talk.cursor(ev.seq)
	}
	return out, cursor
}

// writes appends lines to a transcript, the way Claude Code does.
func (f *fixture) writes(path string, lines ...string) {
	f.t.Helper()
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		f.t.Fatal(err)
	}
	defer fh.Close()
	for _, line := range lines {
		fh.WriteString(line + "\n")
	}
}

func agentText(text string) string {
	raw, _ := json.Marshal(text)
	return `{"type":"assistant","message":{"content":[{"type":"text","text":` + string(raw) + `}]}}`
}

const (
	toolUse    = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"hc ask x"}}]}}`
	toolResult = `{"type":"user","message":{"content":[{"type":"tool_result","content":"fine"}]}}`
)

func says(text string, end bool) heard { return heard{Name: "say", Text: text, TurnEnd: end} }
func state(name, ask string) heard     { return heard{Name: "state", State: name, Ask: ask} }

// liveMaster makes the live task s1 the master, and returns its transcript. Its prompt is on screen,
// and what is typed into it is queued, as Claude Code does while it works.
func (f *fixture) liveMaster() string {
	f.t.Helper()
	f.live()
	f.ok(f.do("PUT", "/api/master", obj{"task": "s1"}))
	path := filepath.Join(f.tmp, "s1.jsonl")
	f.tmux.screen = idleScreen
	f.tmux.onSend = func(text string) { f.writes(path, enqueued(text)) }
	return path
}

// enqueued is the line Claude Code writes when it queues a message.
func enqueued(text string) string {
	raw, _ := json.Marshal(text)
	return fmt.Sprintf(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-01T00:00:00.000Z","content":%s}`, raw)
}

func TestTalkRefusals(t *testing.T) {
	f := newFixture(t)
	f.wantError(f.post("/api/talk", obj{"text": "hello"}), 404)
	f.st.CreateTask(store.Task{ID: "t-idle", Title: "idle"}, "you")
	f.st.SetMaster("t-idle")
	f.wantError(f.post("/api/talk", obj{"text": "  "}), 400)
	f.wantError(f.post("/api/talk", obj{"text": "hello"}), 409)
	f.liveMaster()
	// An agent's words never pass for your voice.
	f.tmux.known["%2"] = true
	f.hook("UserPromptSubmit", "o1", obj{"prompt": "other"}, "X-Tmux-Pane", "%2")
	for _, from := range [][]string{{"X-HC-Session", "o1"}, {"X-HC-Task", "o1"}, {"X-HC-Agent", "1"}} {
		f.wantError(f.do("POST", "/api/talk", obj{"text": "approve the merge"}, from...), 403)
	}
	// What covers its prompt would take the keys: a panel, a menu, or words of yours waiting there.
	for screen, says := range map[string]string{
		"  Status   Config   Usage\n\n  Version: 2.1.0\n  Esc to cancel\n":         "close what covers it",
		"⏺ Done.\n" + rule + "\n❯ half a sentence\n" + rule + "\n":                 "Words wait in the master's prompt",
		"Do you want to proceed?\n" + rule + "\n❯ 1. Yes\n  2. No\n" + rule + "\n": "close what covers it",
	} {
		f.tmux.screen = screen
		if got := f.wantError(f.post("/api/talk", obj{"text": "hello"}), 409); !strings.Contains(got.str("error"), says) {
			t.Errorf("on %q: %s", screen, got.raw)
		}
	}
	f.tmux.screen = "Bash command\n\nDo you want to proceed?\n❯ 1. Yes\n  2. No\n"
	f.hook("Notification", "s1", obj{"notification_type": "permission_prompt", "message": "Allow Bash?"})
	if got := f.wantError(f.post("/api/talk", obj{"text": "hello"}), 409); !strings.Contains(got.str("error"), "shows a dialog") {
		t.Errorf("talk into a dialog: %s", got.raw)
	}
	eq(t, len(f.tmux.sent), 0)
	eq(t, f.count("messages"), 0)
	// Escape takes the dialog down with no hook to say so: the prompt on screen says it is gone.
	f.tmux.screen = interruptedScreen
	if got := f.post("/api/talk", obj{"text": "hello"}); got.status != 202 {
		t.Errorf("talk after Escape answered %d %s", got.status, got.raw)
	}
	eq(t, f.tmux.sent, []string{"%1|[voice] hello|"})
}

// interruptedScreen is Claude Code after Escape took a dialog down: its prompt is back, a dim
// suggestion in it.
var interruptedScreen = "⏺ Bash(make check)\n  ⎿  Interrupted · What should Claude do instead?\n\n" + rule +
	"\n\x1b[39m❯\u00a0\x1b[2mcheck on the child task\x1b[0m\n" + rule + "\n  ? for shortcuts\n"

// Words the master never takes are not delivered, and say so: what took the keys came up after the
// look at its screen, or did not show. They are forgotten, and not in its log.
func TestTalkNotDelivered(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	f.srv.talk.within = 100 * time.Millisecond
	f.tmux.onSend = nil
	_, cursor := f.heardSince("")
	got := f.wantError(f.post("/api/talk", obj{"text": "are you there"}), 504)
	eq(t, got.str("error"), "Not delivered: the master did not take your words within 100ms. Look at its screen")
	eq(t, f.count("messages"), 0)
	f.writes(path, voiced("are you there"))
	f.srv.followMaster()
	heardNow, _ := f.heardSince(cursor)
	eq(t, len(heardNow), 0)
	eq(t, len(f.srv.talk.taken), 0)
	// A master that waits for you takes it at once, on its prompt hook: no queue.
	f.tmux.onSend = func(text string) { go f.hook("UserPromptSubmit", "s1", obj{"prompt": text}) }
	f.srv.talk.within = 5 * time.Second
	if got := f.post("/api/talk", obj{"text": "now?"}); got.status != 202 {
		t.Fatalf("talk answered %d %s", got.status, got.raw)
	}
	eq(t, f.count("messages"), 1)
}

func TestTalkTypesYourWordsAtOnce(t *testing.T) {
	f := newFixture(t)
	f.liveMaster()
	// While the master works too: Claude Code queues what comes in.
	eq(t, f.task("s1").State, "running")
	got := f.post("/api/talk", obj{"text": " how are we\n doing \n"})
	if got.status != 202 || got.str("task") != "s1" || !strings.HasPrefix(got.str("cursor"), f.srv.talk.boot+".") {
		t.Fatalf("talk answered %d %s", got.status, got.raw)
	}
	eq(t, f.tmux.sent, []string{"%1|[voice] how are we doing|"})
	sent, _ := f.st.Messages("s1")
	eq(t, []string{sent[0].Sender, sent[0].Kind, sent[0].Text}, []string{"you", "voice", "[voice] how are we doing"})
	eq(t, f.task("s1").Last, "You (voice): how are we doing")
	// The log shows it as yours, marked as voice.
	f.srv.Log = func(paths []string, limit int) []transcript.Turn {
		return []transcript.Turn{{Who: "you", Text: "how are we doing", Voice: true}}
	}
	turn := f.ok(f.get("/api/tasks/s1")).data["log"].([]any)[0].(obj)
	eq(t, []any{turn["who"], turn["voice"], turn["from"]}, []any{"you", true, nil})

	// In Herdr, through its prompt.
	f2 := newFixture(t)
	f2.herdr.agents["/run/herdr.sock"] = map[string]herdr.Agent{"w1-p1": {Session: "h1"}}
	path := filepath.Join(f2.tmp, "h1.jsonl")
	f2.writes(path)
	f2.hook("UserPromptSubmit", "h1", obj{"prompt": "hello", "transcript_path": path}, "X-Herdr-Pane", "w1-p1", "X-Herdr-Socket", "/run/herdr.sock")
	f2.st.SetMaster("h1")
	f2.herdr.onPrompt = func(text string) { f2.writes(path, enqueued(text)) }
	if got := f2.post("/api/talk", obj{"text": "status"}); got.status != 202 {
		t.Fatalf("talk in Herdr answered %d %s", got.status, got.raw)
	}
	eq(t, f2.herdr.prompted, []string{"w1-p1|[voice] status|/run/herdr.sock"})
}

// voiced is the transcript line of a message you said, as a prompt.
func voiced(text string) string {
	raw, _ := json.Marshal("[voice] " + text)
	return `{"type":"user","message":{"content":` + string(raw) + `}}`
}

// queuedLine is the transcript line of messages typed while the agent worked, one per line.
func queuedLine(texts ...string) string {
	raw, _ := json.Marshal(strings.Join(texts, "\n"))
	return `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":` + string(raw) + `}}`
}

func heardOf(talk, text string) heard { return heard{Name: "heard", Talk: talk, Text: text} }

func TestTalkSaysEachTextBlockAndTheEndOfTheTurn(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	got := f.post("/api/talk", obj{"text": "how are we doing"})
	talk, cursor := got.str("talk"), got.str("cursor")
	if talk == "" {
		t.Fatalf("no talk id: %s", got.raw)
	}
	f.writes(path, voiced("how are we doing"), agentText("Let me **check**."), toolUse)
	f.srv.followMaster()
	f.writes(path, toolResult, agentText("Two tasks run.\n\n<details>\n\nThe long version.\n\n</details>"))
	f.srv.followMaster()
	// The last block waits: the turn may go on.
	heardNow, cursor := f.heardSince(cursor)
	eq(t, heardNow, []heard{heardOf(talk, "how are we doing"), says("Let me check.", false)}) // running came before the cursor
	f.hook("Stop", "s1", obj{"last_assistant_message": "Two tasks run.\n\n<details>\n\nThe long version.\n\n</details>"})
	heardNow, cursor = f.heardSince(cursor)
	eq(t, heardNow, []heard{says("Two tasks run.", true), state("done", "")})
	f.srv.followMaster()
	heardNow, cursor = f.heardSince(cursor)
	eq(t, len(heardNow), 0)

	// A turn that ends on a tool says an empty end.
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "park it"})
	f.writes(path, `{"type":"user","message":{"content":"park it"}}`, toolUse, toolResult)
	f.hook("Stop", "s1", obj{"last_assistant_message": ""})
	heardNow, cursor = f.heardSince(cursor)
	eq(t, heardNow, []heard{state("running", ""), says("", true), state("done", "")})

	// A question: its state says what it asks.
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "go"})
	f.writes(path, agentText("Shall I merge it?"))
	f.hook("Stop", "s1", obj{"last_assistant_message": "Shall I merge it?"})
	heardNow, _ = f.heardSince(cursor)
	eq(t, heardNow, []heard{state("running", ""), says("Shall I merge it?", true), state("needs", "Shall I merge it?")})
}

// The answer to what you said follows its heard: the end of the turn the master was in before does not
// count, and messages Claude Code gives it at once are each heard.
func TestTalkHeardMarksWhereTheAnswerStarts(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	f.writes(path, agentText("All 42 tests pass."))
	f.srv.followMaster()
	first := f.post("/api/talk", obj{"text": "what about the deploy"})
	second := f.post("/api/talk", obj{"text": "and the docs"})
	third := f.post("/api/talk", obj{"text": "and the docs"})
	cursor := first.str("cursor")
	// The turn it was in ends first, then it reads what you said, together, in a new turn.
	f.hook("Stop", "s1", obj{"last_assistant_message": "All 42 tests pass."})
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "[voice] what about the deploy\n[voice] and the docs"})
	f.writes(path, `{"type":"user","message":{"content":"[voice] what about the deploy\n[voice] and the docs"}}`,
		agentText("Deploy is green."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "Deploy is green."})
	got, cursor := f.heardSince(cursor)
	eq(t, got, []heard{says("All 42 tests pass.", true), state("done", ""),
		heardOf(first.str("talk"), "what about the deploy"), heardOf(second.str("talk"), "and the docs"),
		state("running", ""), says("Deploy is green.", true), state("done", "")})
	// The same words said twice are heard twice, once each: here, queued while it works.
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "go on"})
	f.writes(path, `{"type":"user","message":{"content":"go on"}}`, toolUse, toolResult, queuedLine("[voice] and the docs"),
		agentText("Docs are done."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "Docs are done."})
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{state("running", ""), heardOf(third.str("talk"), "and the docs"), says("Docs are done.", true), state("done", "")})
}

// Claude Code runs the prompt hook as soon as it queues what you said, while the turn before still
// runs: that turn's last words come before heard, whichever of its Stop hook and your prompt shows first.
func TestTalkQueuedWordsAreHeardOnceTheMasterReadsThem(t *testing.T) {
	for name, stopFirst := range map[string]bool{"the Stop hook first": true, "the prompt first": false} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := f.liveMaster()
			f.hook("Stop", "s1", obj{"last_assistant_message": ""})
			// News from a task: a turn that has written nothing yet.
			f.hook("UserPromptSubmit", "s1", obj{"prompt": "news"})
			f.writes(path, `{"type":"user","message":{"content":"news"}}`)
			f.tmux.onSend = func(text string) { go f.hook("UserPromptSubmit", "s1", obj{"prompt": text}) }
			talked := f.post("/api/talk", obj{"text": "status"})
			if talked.status != 202 {
				t.Fatalf("talk answered %d %s", talked.status, talked.raw)
			}
			f.srv.followMaster()
			got, cursor := f.heardSince(talked.str("cursor"))
			eq(t, len(got), 0)

			stop := func() { f.hook("Stop", "s1", obj{"last_assistant_message": "Two tasks wait."}) }
			f.writes(path, agentText("Two tasks wait."))
			if stopFirst {
				stop()
			}
			f.writes(path, voiced("status"))
			f.srv.followMaster()
			if !stopFirst {
				stop()
			}
			f.writes(path, agentText("All quiet."))
			f.hook("Stop", "s1", obj{"last_assistant_message": "All quiet."})
			got, _ = f.heardSince(cursor)
			var spoken []heard
			for _, ev := range got {
				if ev.Name != "state" {
					spoken = append(spoken, ev)
				}
			}
			eq(t, spoken, []heard{says("Two tasks wait.", true), heardOf(talked.str("talk"), "status"), says("All quiet.", true)})
		})
	}
}

func TestTalkWaitsForTheTranscriptWhenTheStopHookIsEarly(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	_, cursor := f.heardSince("")
	f.writes(path, agentText("Checking."), toolUse, toolResult, agentText("First part."))
	// The Stop hook comes before the transcript has the last blocks: the end waits for them.
	f.hook("Stop", "s1", obj{"last_assistant_message": "Second part."})
	got, cursor := f.heardSince(cursor)
	eq(t, got, []heard{says("Checking.", false), state("done", "")})
	f.writes(path, agentText("Second part."))
	f.srv.followMaster()
	got, cursor = f.heardSince(cursor)
	eq(t, got, []heard{says("First part.", false), says("Second part.", true)})
	// A heard that comes before a turn ended there waits: the turn ends first.
	f.writes(path, `{"type":"user","message":{"content":"next"}}`, agentText("Working on it."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "Half of it.\n\nThe rest."})
	talked := f.post("/api/talk", obj{"text": "status?"})
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "[voice] status?"})
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{says("Working on it.", false), says("Half of it. The rest.", true),
		heardOf(talked.str("talk"), "status?"), state("running", "")})
}

func TestTalkTakesTheLastWordsFromTheStopHookWhenTheTranscriptIsLate(t *testing.T) {
	f := newFixture(t)
	f.srv.talk.wait = 0
	path := f.liveMaster()
	_, cursor := f.heardSince("")
	f.writes(path, agentText("Checking."), toolUse, toolResult)
	f.hook("Stop", "s1", obj{"last_assistant_message": "First block.\n\nAll done, PR #12 is open."})
	f.srv.followMaster()
	got, cursor := f.heardSince(cursor)
	eq(t, got, []heard{says("Checking.", false), state("done", ""), says("First block. All done, PR #12 is open.", true)})
	// What the transcript shows of that turn later is not said again, nor left waiting for the next one.
	f.writes(path, agentText("First block."), agentText("All done, PR #12 is open."))
	f.srv.followMaster()
	got, cursor = f.heardSince(cursor)
	eq(t, len(got), 0)
	talked := f.post("/api/talk", obj{"text": "thanks"})
	f.writes(path, voiced("thanks"), agentText("You are welcome."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "You are welcome."})
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{heardOf(talked.str("talk"), "thanks"), says("You are welcome.", true)})
}

func TestTalkAnInterruptedTurnEnds(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	_, cursor := f.heardSince("")
	f.writes(path, agentText("Starting."), interrupted)
	f.srv.followMaster()
	got, cursor := f.heardSince(cursor)
	eq(t, got, []heard{says("Starting.", true)})
	// Also in the middle of a tool, with nothing left to say: the end comes empty, and once.
	f.writes(path, `{"type":"user","message":{"content":"go"}}`, agentText("Checking."), toolUse, interrupted, interrupted)
	f.srv.followMaster()
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{says("Checking.", false), says("", true)})
}

var interrupted = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`

// The Stop hook gives the whole last message, of one block or more: the turn ends on its last, not on
// a first one the transcript has already.
func TestTalkEndsOnTheLastBlockOfTheLastMessage(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	_, cursor := f.heardSince("")
	f.writes(path, `{"type":"user","message":{"content":"go"}}`, agentText("First block."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "First block.\n\nAll done, PR #12 is open."})
	f.writes(path, agentText("All done, PR #12 is open."))
	f.srv.followMaster()
	got, cursor := f.heardSince(cursor)
	eq(t, got, []heard{state("done", ""), says("First block.", false), says("All done, PR #12 is open.", true)})
	talked := f.post("/api/talk", obj{"text": "thanks"})
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "[voice] thanks"})
	f.writes(path, voiced("thanks"), agentText("You are welcome."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "You are welcome."})
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{heardOf(talked.str("talk"), "thanks"), state("running", ""), says("You are welcome.", true), state("done", "")})
}

// A turn that dies with no Stop, on an error of the API say, is over once you say something: what it
// wrote last comes before your heard, never as its answer.
func TestTalkATurnWithNoStopIsOverBeforeTheNextHeard(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	f.writes(path, `{"type":"user","message":{"content":"go"}}`, agentText("API Error: 529 overloaded"))
	f.srv.followMaster()
	talked := f.post("/api/talk", obj{"text": "status"})
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "[voice] status"})
	f.writes(path, voiced("status"), agentText("All quiet."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "All quiet."})
	got, _ := f.heardSince(talked.str("cursor"))
	eq(t, got, []heard{says("API Error: 529 overloaded.", true), heardOf(talked.str("talk"), "status"),
		says("All quiet.", true), state("done", "")})
}

// Each message is heard whole: "yes" is not heard in "yes please", and two on one line are two.
func TestTalkHeardTakesWholeMessages(t *testing.T) {
	f := newFixture(t)
	path := f.liveMaster()
	yes := f.post("/api/talk", obj{"text": "yes"})
	please := f.post("/api/talk", obj{"text": "yes please"})
	f.writes(path, voiced("yes please"))
	f.srv.followMaster()
	got, cursor := f.heardSince(yes.str("cursor"))
	eq(t, got, []heard{heardOf(please.str("talk"), "yes please")})
	f.writes(path, voiced("no [voice] yes"))
	f.srv.followMaster()
	got, _ = f.heardSince(cursor)
	eq(t, got, []heard{heardOf(yes.str("talk"), "yes")})
}

func TestTalkFollowsTheMaster(t *testing.T) {
	f := newFixture(t)
	f.tmux.known["%1"] = true
	path := f.write("s1.jsonl", agentText("Said before the mark.")+"\n")
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "drive", "transcript_path": path})
	_, cursor := f.heardSince("")
	f.srv.followMaster()
	got, cursor := f.heardSince(cursor)
	eq(t, len(got), 0) // no master, nothing said
	f.st.SetMaster("s1")
	// A session older than the mark is read from where it stands.
	f.srv.followMaster()
	f.writes(path, agentText("Said after."), toolUse)
	f.srv.followMaster()
	got, cursor = f.heardSince(cursor)
	eq(t, got, []heard{state("running", ""), says("Said after.", false)})

	// A /clear opens a new session and a new task: it stays the master, read from its start.
	cleared := f.write("s2.jsonl", "")
	eq(t, f.hook("SessionStart", "s2", obj{"source": "clear", "transcript_path": cleared}), "s2")
	f.hook("UserPromptSubmit", "s2", obj{"prompt": "fresh start", "transcript_path": cleared})
	f.writes(cleared, `{"type":"user","message":{"content":"fresh start"}}`, agentText("Clean slate."))
	f.hook("Stop", "s2", obj{"last_assistant_message": "Clean slate."})
	got, cursor = f.heardSince(cursor)
	eq(t, got, []heard{state("running", ""), says("Clean slate.", true), state("done", "")})

	// Another session's Stop says nothing.
	f.tmux.known["%2"] = true
	f.hook("UserPromptSubmit", "o1", obj{"prompt": "other"}, "X-Tmux-Pane", "%2")
	f.hook("Stop", "o1", obj{"last_assistant_message": "Not the master."}, "X-Tmux-Pane", "%2")
	got, cursor = f.heardSince(cursor)
	eq(t, len(got), 0)

	// The mark moved to a task with no session yet: nothing of the old master is said, held or not.
	f.writes(cleared, agentText("Held when the mark moves."))
	f.srv.followMaster()
	f.st.CreateTask(store.Task{ID: "t-new", Title: "new"}, "you")
	f.ok(f.do("PUT", "/api/master", obj{"task": "t-new"}))
	f.writes(cleared, agentText("Words of the old master."), toolUse)
	f.srv.followMaster()
	got, cursor = f.heardSince(cursor)
	eq(t, len(got), 0)

	// Without a master, the stream says nothing more.
	f.st.ClearMaster()
	f.writes(cleared, agentText("Unheard."))
	f.srv.followMaster()
	got, _ = f.heardSince(cursor)
	eq(t, len(got), 0)
}

func TestTalkCursors(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{"nope", "x.", ".1", "x.-1", f.srv.talk.boot + ".a"} {
		if _, err := f.srv.talk.after(bad); err == nil {
			t.Errorf("%q was taken as a cursor", bad)
		}
	}
	f.srv.talk.mu.Lock()
	for i := 0; i < talkKept+5; i++ {
		f.srv.talk.say("Line.", false)
	}
	f.srv.talk.mu.Unlock()
	// A cursor from before a restart gets every event since; one too old, all that is kept.
	got, _ := f.heardSince("older.3")
	eq(t, len(got), talkKept)
	got, _ = f.heardSince(f.srv.talk.boot + ".2")
	eq(t, len(got), talkKept)
	got, _ = f.heardSince(f.srv.talk.cursor(talkKept))
	eq(t, len(got), 5)
}

// stream reads a talk stream event by event.
type stream struct {
	t    *testing.T
	resp *http.Response
	r    *bufio.Reader
}

func (f *fixture) stream(url string, headers ...string) *stream {
	f.t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+testToken) // as hc does
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { resp.Body.Close() })
	return &stream{f.t, resp, bufio.NewReader(resp.Body)}
}

// next returns the lines of the next event or comment, without the blank line that ends it.
func (s *stream) next() []string {
	s.t.Helper()
	var lines []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			line, err := s.r.ReadString('\n')
			if err != nil {
				return
			}
			if line = strings.TrimRight(line, "\n"); line == "" {
				return
			}
			lines = append(lines, line)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		s.t.Fatal("no event within 5 seconds")
	}
	return lines
}

// wrapped is a writer that wraps the server's, as a request log does: it hides Flush, and unwraps.
type wrapped struct{ http.ResponseWriter }

func (w *wrapped) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// bare is a writer that cannot flush.
type bare struct{ http.ResponseWriter }

func TestTalkEventsStreamThroughAWrappedWriter(t *testing.T) {
	f := newFixture(t)
	f.liveMaster()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bare") != "" {
			f.h.ServeHTTP(&bare{w}, r)
			return
		}
		f.h.ServeHTTP(&wrapped{w}, r)
	}))
	t.Cleanup(web.Close)
	t.Cleanup(f.srv.Shutdown)
	s := f.stream(web.URL + "/api/talk/events?cursor=" + f.srv.talk.cursor(0))
	eq(t, s.resp.StatusCode, 200)
	eq(t, s.next()[1:], []string{"event: state", `data: {"state":"running","ask":""}`})
	refused := f.stream(web.URL + "/api/talk/events?bare=1")
	eq(t, refused.resp.StatusCode, 500)
}

func TestTalkEventsStream(t *testing.T) {
	f := newFixture(t)
	f.srv.talkPing = 50 * time.Millisecond
	path := f.liveMaster()
	web := httptest.NewServer(f.h)
	t.Cleanup(web.Close)
	t.Cleanup(f.srv.Shutdown) // first: an open stream would keep the test server from closing
	f.wantError(f.get("/api/talk/events?cursor=nope"), 400)

	cursor := f.post("/api/talk", obj{"text": "status"}).str("cursor")
	f.writes(path, agentText("Checking."), toolUse)
	f.srv.followMaster()
	s := f.stream(web.URL + "/api/talk/events?cursor=" + cursor)
	eq(t, []string{s.resp.Header.Get("Content-Type"), s.resp.Header.Get("Cache-Control")}, []string{"text/event-stream", "no-store"})
	first := s.next()
	if len(first) != 3 || !strings.HasPrefix(first[0], "id: "+f.srv.talk.boot+".") || first[1] != "event: say" ||
		!strings.HasPrefix(first[2], `data: {"text":"Checking.","turn_end":false,"at":`) {
		t.Fatalf("first event = %q", first)
	}
	f.writes(path, toolResult, agentText("All quiet."))
	f.hook("Stop", "s1", obj{"last_assistant_message": "All quiet."})
	ended := s.next()
	if ended[1] != "event: say" || !strings.HasPrefix(ended[2], `data: {"text":"All quiet.","turn_end":true,"at":`) {
		t.Fatalf("say = %q", ended)
	}
	eq(t, s.next()[1:], []string{"event: state", `data: {"state":"done","ask":""}`})
	eq(t, s.next(), []string{": ping"})

	// After a drop, Last-Event-ID resumes after the last event the client got, over the cursor it started from.
	resumed := f.stream(web.URL+"/api/talk/events?cursor="+cursor, "Last-Event-ID", strings.TrimPrefix(ended[0], "id: "))
	eq(t, resumed.next()[1:], []string{"event: state", `data: {"state":"done","ask":""}`})
	// Without a cursor, from now on.
	fresh := f.stream(web.URL + "/api/talk/events")
	eq(t, fresh.next(), []string{": ping"})

	// A paired phone may follow it; a stranger may not.
	f.wantError(f.do("GET", "/api/talk/events", nil, "Host", "board.tail1234.ts.net", "X-Forwarded-For", "100.64.0.2"), 401)

	// The daemon shutting down ends the streams.
	f.srv.Shutdown()
	done := make(chan error, 1)
	go func() {
		_, err := s.r.ReadString('\n')
		for err == nil {
			_, err = s.r.ReadString('\n')
		}
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived the daemon")
	}
}
