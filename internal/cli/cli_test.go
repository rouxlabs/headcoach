package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rouxlabs/headcoach/internal/api"
	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/client"
	"github.com/rouxlabs/headcoach/internal/config"
	"github.com/rouxlabs/headcoach/internal/herdr"
	"github.com/rouxlabs/headcoach/internal/install"
	"github.com/rouxlabs/headcoach/internal/keys"
	"github.com/rouxlabs/headcoach/internal/server"
	"github.com/rouxlabs/headcoach/internal/sh"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/tmux"
	"github.com/rouxlabs/headcoach/internal/tui"
)

// fakeTmux is a tmux where every pane it was told about exists, and that remembers what was typed.
type fakeTmux struct {
	panes  map[string]bool
	opened map[string]bool // the panes the board opened, in its own server
	sent   []string
	screen string            // what its panes show, "the screen" unless set
	onSend func(text string) // what the session does with a message typed into it
}

func (f *fakeTmux) Installed() bool { return true }
func (f *fakeTmux) Available() bool { return true }

// Panes lists those of the board's own server apart: only the panes it opened there.
func (f *fakeTmux) Panes(socket string) map[string]bool {
	if !strings.HasSuffix(socket, "tmux.sock") {
		return f.panes
	}
	out := map[string]bool{}
	for pane := range f.opened {
		if f.panes[pane] {
			out[pane] = true
		}
	}
	return out
}

func (f *fakeTmux) RenameWindow(pane, name, socket string)              {}
func (f *fakeTmux) Capture(pane, socket string) string                  { return cmp.Or(f.screen, "the screen\n") }
func (f *fakeTmux) CaptureStyled(pane, socket string) string            { return f.Capture(pane, socket) }
func (f *fakeTmux) KillPane(pane, socket string)                        { delete(f.panes, pane) }
func (f *fakeTmux) SendKeys(pane string, keys []string, s string) error { return tmux.CheckKeys(keys) }
func (f *fakeTmux) TypeText(pane, text, socket string) error            { return nil }
func (f *fakeTmux) Focus(pane, socket string) error                     { return nil }
func (f *fakeTmux) NewWindow(w tmux.Window) (string, error)             { return f.open() }
func (f *fakeTmux) NewSession(w tmux.Window) (string, error)            { return f.open() }

func (f *fakeTmux) SendText(pane, text, socket string) error {
	f.sent = append(f.sent, pane+"|"+text)
	if f.onSend != nil {
		f.onSend(text)
	}
	return nil
}

func (f *fakeTmux) open() (string, error) {
	pane := fmt.Sprintf("%%%d", 100+len(f.panes))
	f.panes[pane] = true
	if f.opened == nil {
		f.opened = map[string]bool{}
	}
	f.opened[pane] = true
	return pane, nil
}

type fixture struct {
	t    *testing.T
	tmp  string
	url  string
	cfg  *config.Config
	st   *store.Store
	tmux *fakeTmux
	srv  *server.Server
}

// newFixture starts a daemon on a local port, away from the real config, state and Claude Code.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("HC_STATE_DIR", filepath.Join(tmp, "state"))
	t.Setenv("HC_DATA_DIR", filepath.Join(tmp, "data"))
	t.Setenv("HC_CONFIG", filepath.Join(tmp, "config.toml"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	for _, name := range []string{"HC_URL", "HC_PORT", "HC_DB", "HC_TASK", "CLAUDE_CONFIG_DIR", "NO_COLOR",
		"CLAUDECODE", "CLAUDE_CODE_SESSION_ID"} {
		t.Setenv(name, "")
	}
	// No test reaches the service manager of the computer it runs on: hc service would replace its daemon.
	bin := filepath.Join(tmp, "bin")
	for _, name := range []string{"launchctl", "systemctl"} {
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Profiles = []config.Profile{{Name: "team", Command: "claude-team"}}
	f := &fixture{t: t, tmp: tmp, cfg: cfg, st: st, tmux: &fakeTmux{panes: map[string]bool{"%1": true}}}
	f.srv = server.New(cfg, st, f.tmux)
	// The test runs as you: without this, any client would be let in, token or not.
	f.srv.PeerIsYou = func(client, server string) bool { return false }
	if f.srv.Token, err = config.NewToken(); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(f.srv.Handler())
	t.Cleanup(func() { web.Close(); st.Close() })
	looking := make(chan struct{})
	go f.srv.RunTalk(looking) // as the daemon does: what the master writes is read at once
	t.Cleanup(func() { close(looking) })
	f.url = web.URL
	return f
}

// hc runs one command line against the daemon and returns its exit status and what it printed.
func (f *fixture) hc(args ...string) (int, string, string) {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(append([]string{"--url", f.url}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// ok runs a command that must succeed and returns what it printed.
func (f *fixture) ok(args ...string) string {
	f.t.Helper()
	code, out, errOut := f.hc(args...)
	if code != 0 {
		f.t.Fatalf("hc %v exited %d: %s", args, code, errOut)
	}
	return out
}

// hook sends one hook event the way hc-hook.sh would.
func (f *fixture) hook(name, sid, pane string, body map[string]any) {
	f.t.Helper()
	payload := map[string]any{"hook_event_name": name, "session_id": sid}
	for k, v := range body {
		payload[k] = v
	}
	raw, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", f.url+"/api/hook", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+config.ReadToken())
	if pane != "" {
		req.Header.Set("X-Tmux-Pane", pane)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		f.t.Fatalf("hook %s: %v %v", name, resp, err)
	}
	resp.Body.Close()
}

func TestParse(t *testing.T) {
	flags := []flag{{name: "all", short: "a"}, {name: "sort", short: "s", value: true}, {name: "dir", short: "c", value: true, multi: true}}
	p, err := parse([]string{"abc", "-a", "--sort=cost", "x", "-c", "one", "-s", "ctx", "--dir", "two", "--", "-n", "--all"}, flags)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.args, []string{"abc", "x", "-n", "--all"}) {
		t.Errorf("args = %v", p.args)
	}
	if !p.has("all") || p.get("sort", "") != "ctx" || !reflect.DeepEqual(p.flags["dir"], []string{"one", "two"}) || p.get("nope", "d") != "d" {
		t.Errorf("flags = %v", p.flags)
	}
	for _, bad := range [][]string{{"--nope"}, {"-s"}, {"--all=yes"}} {
		if _, err := parse(bad, flags); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestLs(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("ls"); !strings.Contains(out, "No open tasks") {
		t.Errorf("empty board printed %q", out)
	}
	f.hook("UserPromptSubmit", "done0001", "", map[string]any{"prompt": "title done0001"})
	transcript := filepath.Join(f.tmp, "run00001.jsonl")
	os.WriteFile(transcript, []byte(`{"type": "assistant", "message": {"id": "m1", "model": "claude-opus-4-5-20251101", "usage": {"input_tokens": 1}}}`+"\n"), 0o644)
	f.hook("UserPromptSubmit", "run00001", "%1", map[string]any{"prompt": "/developer title run00001", "cwd": f.tmp, "transcript_path": transcript})
	f.hook("SubagentStart", "run00001", "%1", map[string]any{"agent_id": "a1", "agent_type": "Explore"})
	f.hook("PreToolUse", "run00001", "%1", map[string]any{"agent_id": "a1", "tool_name": "Skill", "tool_input": map[string]any{"skill": "reviewer"}})
	f.hook("UserPromptSubmit", "need0001", "", map[string]any{"prompt": "title need0001"})
	f.hook("Stop", "need0001", "", map[string]any{"last_assistant_message": "Shall I?"})
	f.ok("move", "done0001", "done")

	lines := strings.Split(strings.TrimRight(f.ok("ls"), "\n"), "\n")
	want := []string{"TASK", "STATE", "PROFILE", "MODEL", "EFFORT", "PERSONA", "REPO", "TMUX", "AGE", "IDLE", "CTX", "IN", "OUT", "CACHE", "COST", "⏱", "↻", "TITLE"}
	if !reflect.DeepEqual(strings.Fields(lines[0]), want) || len(lines) != 5 { // done is hidden without --all
		t.Fatalf("ls printed %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(lines[1], "need0001  Needs me  team     -      -      -  ") || !strings.HasSuffix(lines[1], "title need0001 (closed)") {
		t.Errorf("needs line = %q", lines[1])
	}
	if strings.TrimSpace(lines[2]) != "? Shall I?" || strings.Index(lines[2], "?") != 158 {
		t.Errorf("question line = %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "run00001  Running   team     opus   -      developer ") || !regexp.MustCompile(` - -  +/developer title run00001$`).MatchString(lines[3]) ||
		!strings.Contains(lines[3], " "+filepath.Base(f.tmp)+" ") {
		t.Errorf("running line = %q", lines[3])
	}
	if !strings.HasSuffix(lines[4], "└─ Explore: ") || !strings.Contains(lines[4], " Running                          reviewer ") {
		t.Errorf("agent line = %q", lines[4])
	}
	// The title starts in the same column on every line, counted in runes: ⏱ and ↻ take 3 bytes.
	at := func(line, s string) int { return utf8.RuneCountInString(line[:strings.Index(line, s)]) }
	if at(lines[0], "TITLE") != at(lines[3], "/developer") || at(lines[4], "└─") != at(lines[0], "TITLE") {
		t.Errorf("columns are not aligned:\n%s", strings.Join(lines, "\n"))
	}

	if out := f.ok("ls", "--all"); !strings.Contains(out, "done0001  Done") {
		t.Errorf("ls --all = %s", out)
	}
	var listed []api.Task
	if err := json.Unmarshal([]byte(f.ok("ls", "--json")), &listed); err != nil || len(listed) != 2 {
		t.Errorf("ls --json gave %d tasks, %v", len(listed), err)
	}
	if code, _, errOut := f.hc("ls", "--sort", "size"); code != 2 || !strings.Contains(errOut, "cannot sort by 'size'") {
		t.Errorf("a bad sort gave %d %q", code, errOut)
	}

	// A pinned task goes on top with its sub-agents, its title marked.
	if out := f.ok("pin", "run00001"); out != "run00001  pinned to the top  /developer title run00001\n" {
		t.Errorf("pin printed %q", out)
	}
	lines = strings.Split(strings.TrimRight(f.ok("ls"), "\n"), "\n")
	if !strings.HasPrefix(lines[1], "run00001") || !strings.HasSuffix(lines[1], "  ▲ /developer title run00001") ||
		!strings.HasSuffix(lines[2], "└─ Explore: ") || !strings.HasPrefix(lines[3], "need0001") {
		t.Errorf("ls with a pin:\n%s", strings.Join(lines, "\n"))
	}
	if out := f.ok("unpin", "run00001"); out != "run00001  unpinned  /developer title run00001\n" {
		t.Errorf("unpin printed %q", out)
	}
	if lines = strings.Split(f.ok("ls"), "\n"); !strings.HasPrefix(lines[1], "need0001") {
		t.Errorf("ls after unpin:\n%s", strings.Join(lines, "\n"))
	}
}

func TestMaster(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.hc("master"); code != 1 || !strings.Contains(errOut, "hc master <task>") {
		t.Errorf("master without one gave %d %q", code, errOut)
	}
	f.hook("UserPromptSubmit", "mast0001", "%1", map[string]any{"prompt": "drive the others"})
	if out := f.ok("master", "mast"); out != "mast0001  Running  ◆ drive the others\n" {
		t.Errorf("master <task> printed %q", out)
	}
	if out := f.ok("master"); out != "mast0001  Running  ◆ drive the others\n" {
		t.Errorf("master printed %q", out)
	}
	if lines := strings.Split(f.ok("ls"), "\n"); !strings.HasSuffix(lines[1], "  ◆ drive the others") {
		t.Errorf("ls with a master:\n%s", strings.Join(lines, "\n"))
	}
	var shown struct {
		Task api.Task `json:"task"`
	}
	if err := json.Unmarshal([]byte(f.ok("master", "--json")), &shown); err != nil || !shown.Task.Master {
		t.Errorf("master --json: %+v, %v", shown, err)
	}
	if out := f.ok("master", "off"); out != "No task is the master now\n" {
		t.Errorf("master off printed %q", out)
	}
}

func TestTalk(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.hc("talk", "hello"); code != 1 || !strings.Contains(errOut, "hc master <task>") {
		t.Errorf("talk without a master gave %d %q", code, errOut)
	}
	for _, bad := range [][]string{{"talk"}, {"talk", "--follow", "hello"}, {"talk", "--follow", "--no-wait"}, {"talk", "--timeout", "soon", "hi"}} {
		if code, _, _ := f.hc(bad...); code != 2 {
			t.Errorf("hc %v exited %d", bad, code)
		}
	}
	transcript := filepath.Join(f.tmp, "mast0001.jsonl")
	os.WriteFile(transcript, nil, 0o644)
	f.hook("UserPromptSubmit", "mast0001", "%1", map[string]any{"prompt": "drive the others", "transcript_path": transcript})
	f.ok("master", "mast0001")
	// Words would be lost on a screen where something covers the prompt.
	if code, _, errOut := f.hc("talk", "--no-wait", "hello"); code != 1 || !strings.Contains(errOut, "The master's prompt is not on its screen") {
		t.Errorf("talk on a covered prompt gave %d %q", code, errOut)
	}
	f.listens(transcript)
	if out := f.ok("talk", "--no-wait", "are", "you", "there"); out != "mast0001  sent to the master\n" {
		t.Errorf("talk --no-wait printed %q", out)
	}
	if f.tmux.sent[0] != "%1|[voice] are you there" {
		t.Errorf("typed %q", f.tmux.sent)
	}
	// What the master says before your words are in its transcript belongs to what it was doing:
	// only what it says after is printed, until its turn ends.
	go func() {
		f.waitMessages(2)
		f.write(transcript, agentLine("Still on the last one."), voiceLine("how is it going"),
			agentLine("Checking `1a2b3c4d`."), agentLine("All **quiet**."))
		f.hook("Stop", "mast0001", "%1", map[string]any{"last_assistant_message": "All **quiet**."})
	}()
	if out := f.ok("talk", "how", "is", "it", "going"); out != "Checking.\nAll quiet.\n" {
		t.Errorf("talk printed %q", out)
	}
	// A question that ends the turn is the answer, also when the Stop hook comes before the transcript.
	go func() {
		f.waitMessages(3)
		f.write(transcript, voiceLine("is it ready"))
		f.hook("UserPromptSubmit", "mast0001", "%1", map[string]any{"prompt": "[voice] is it ready", "transcript_path": transcript})
		f.hook("Stop", "mast0001", "%1", map[string]any{"last_assistant_message": "Shall I merge it?"})
		time.Sleep(50 * time.Millisecond)
		f.write(transcript, agentLine("Shall I merge it?"))
	}()
	if out := f.ok("talk", "is", "it", "ready"); out != "Shall I merge it?\n" {
		t.Errorf("talk ending on a question printed %q", out)
	}
	// A dialog stops the wait, also before the master reads your words: the turn cannot end before you
	// answer it.
	go func() {
		f.waitMessages(4)
		f.hook("UserPromptSubmit", "mast0001", "%1", map[string]any{"prompt": "go on", "transcript_path": transcript})
		f.hook("Notification", "mast0001", "%1", map[string]any{"notification_type": "permission_prompt", "message": "Allow Bash?"})
	}()
	if code, _, errOut := f.hc("talk", "merge", "it"); code != 1 || !strings.Contains(errOut, "The master waits for you: Allow Bash?") {
		t.Errorf("talk into a dialog gave %d %q", code, errOut)
	}
	f.hook("Stop", "mast0001", "%1", map[string]any{"last_assistant_message": "Merged."})
	if code, _, errOut := f.hc("talk", "--timeout", "200ms", "and now?"); code != 1 || !strings.Contains(errOut, "did not end within 200ms") {
		t.Errorf("talk with no answer gave %d %q", code, errOut)
	}
	// From a session it is an agent that talks, and the master takes it for no voice of yours.
	t.Setenv("CLAUDECODE", "1")
	if code, _, errOut := f.hc("talk", "approve it"); code != 1 || !strings.Contains(errOut, "hc reply mast0001") {
		t.Errorf("talk from a session gave %d %q", code, errOut)
	}
}

func TestTalkJSON(t *testing.T) {
	f := newFixture(t)
	transcript := filepath.Join(f.tmp, "mast0001.jsonl")
	os.WriteFile(transcript, nil, 0o644)
	f.hook("UserPromptSubmit", "mast0001", "%1", map[string]any{"prompt": "drive", "transcript_path": transcript})
	f.ok("master", "mast0001")
	f.listens(transcript)
	go func() {
		f.waitMessages(1)
		f.write(transcript, voiceLine("wrap up"), agentLine("Done."))
		f.hook("Stop", "mast0001", "%1", map[string]any{"last_assistant_message": "Done."})
	}()
	lines := strings.Split(strings.TrimSpace(f.ok("talk", "--json", "wrap up")), "\n")
	var events []client.Event
	for _, line := range lines {
		var ev client.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		events = append(events, ev)
	}
	// One object per event, its data as the stream has it: the master heard you, then the end of its turn.
	if len(events) != 2 || events[0].Name != "heard" || !strings.HasPrefix(string(events[0].Data), `{"talk":"`) ||
		events[1].Name != "say" || !strings.HasPrefix(string(events[1].Data), `{"text":"Done.","turn_end":true,`) ||
		!strings.HasPrefix(lines[1], `{"event":"say","id":"`) {
		t.Errorf("talk --json printed:\n%s", strings.Join(lines, "\n"))
	}
}

// listens shows Claude Code's prompt on the master's screen, and queues what is typed into it, as
// Claude Code does while it works.
func (f *fixture) listens(transcript string) {
	rule := strings.Repeat("─", 40)
	f.tmux.screen = "⏺ Done.\n\n" + rule + "\n❯ \n" + rule + "\n"
	f.tmux.onSend = func(text string) {
		raw, _ := json.Marshal(text)
		f.write(transcript, fmt.Sprintf(`{"type":"queue-operation","operation":"enqueue","content":%s}`, raw))
	}
}

// waitMessages waits until the daemon has given the master n messages.
func (f *fixture) waitMessages(n int) {
	for sent, _ := f.st.Messages("mast0001"); len(sent) < n; sent, _ = f.st.Messages("mast0001") {
		time.Sleep(10 * time.Millisecond)
	}
}

// write adds lines to a transcript.
func (f *fixture) write(path string, lines ...string) {
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		f.t.Error(err)
		return
	}
	defer fh.Close()
	for _, line := range lines {
		fmt.Fprintln(fh, line)
	}
}

// agentLine is a transcript line of the agent writing text.
func agentLine(text string) string {
	raw, _ := json.Marshal(text)
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"text","text":%s}]}}`, raw)
}

// voiceLine is a transcript line of your words, typed by hc talk.
func voiceLine(text string) string {
	raw, _ := json.Marshal(board.VoiceLabel + text)
	return fmt.Sprintf(`{"type":"user","message":{"content":%s}}`, raw)
}

// A reply an agent sends from its session reaches the other task with a label, and show names the sender.
func TestReplyFromAnotherTask(t *testing.T) {
	f := newFixture(t)
	f.tmux.panes["%2"] = true
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "fix it"})
	f.hook("UserPromptSubmit", "c0ffee00-s2", "%2", map[string]any{"prompt": "coordinate"})
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "c0ffee00-s2")
	f.ok("reply", "abcd", "stop", "there")
	if len(f.tmux.sent) != 1 || f.tmux.sent[0] != "%1|[from task c0ffee00] stop there" {
		t.Errorf("sent %q", f.tmux.sent)
	}
	transcript := filepath.Join(f.tmp, "s1.jsonl")
	os.WriteFile(transcript, []byte(`{"type": "user", "message": {"content": "fix it"}}
{"type": "user", "message": {"content": "[from task c0ffee00] stop there"}}
`), 0o644)
	f.hook("Stop", "abcd1234-s1", "%1", map[string]any{"transcript_path": transcript, "last_assistant_message": "Stopped."})
	if out := f.ok("show", "abcd"); !strings.Contains(out, "\nyou   | fix it\ntask  | [from task c0ffee00] stop there\n") {
		t.Errorf("show does not name the sender:\n%s", out)
	}
}

// hc new --kind and --ref, and hc kind, say what drives a task; hc ls --json carries it.
func TestKind(t *testing.T) {
	f := newFixture(t)
	id := strings.Fields(f.ok("new", "--kind", "todo", "--ref", "https://example.com/todo/1", "-t", "Fix", "fix it"))[0]
	if out := f.ok("kind", id, "mr", "https://github.com/acme/repo/pull/7"); out != id+"  mr  https://github.com/acme/repo/pull/7\n" {
		t.Errorf("kind printed %q", out)
	}
	if out := f.ok("kind", id, "none"); out != id+"  mr  https://github.com/acme/repo/pull/7\n" { // derived from the ref
		t.Errorf("kind none printed %q", out)
	}
	if code, _, errOut := f.hc("kind", id, "chore"); code != 1 || !strings.Contains(errOut, "Unknown kind 'chore'") {
		t.Errorf("a bad kind gave %d %q", code, errOut)
	}
	if code, _, errOut := f.hc("new", "--kind", "chore", "x"); code != 1 || !strings.Contains(errOut, "Unknown kind 'chore'") {
		t.Errorf("new with a bad kind gave %d %q", code, errOut)
	}
	var listed []api.Task
	if err := json.Unmarshal([]byte(f.ok("ls", "--json")), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("ls --json gave %d tasks, %v", len(listed), err)
	}
	if got := listed[0]; got.Kind != "" || got.ShownKind != "mr" || got.Ref != "https://github.com/acme/repo/pull/7" {
		t.Errorf("ls --json: kind %q, shown %q, ref %q", got.Kind, got.ShownKind, got.Ref)
	}
}

// hc ls -p keeps the tasks of a profile, with the tasks above and below them.
func TestLsProfile(t *testing.T) {
	f := newFixture(t)
	f.cfg.Profiles = append(f.cfg.Profiles, config.Profile{Name: "personal", Command: "claude-personal"})
	boss := strings.Fields(f.ok("new", "-p", "personal", "-t", "Boss", "drive"))[0]
	kid := strings.Fields(f.ok("new", "-p", "team", "-t", "Kid", "--parent", boss, "do it"))[0]
	lone := strings.Fields(f.ok("new", "-p", "team", "-t", "Lone", "alone"))[0]
	listed := func(args ...string) []string {
		var tasks []api.Task
		if err := json.Unmarshal([]byte(f.ok(append([]string{"ls", "--json"}, args...)...)), &tasks); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range tasks {
			ids = append(ids, x.Short)
		}
		sort.Strings(ids)
		return ids
	}
	sorted := func(ids ...string) []string { sort.Strings(ids); return ids }
	if got, want := listed(), sorted(boss, kid, lone); !reflect.DeepEqual(got, want) {
		t.Errorf("ls = %v, want %v", got, want)
	}
	if got, want := listed("-p", "team"), sorted(boss, kid, lone); !reflect.DeepEqual(got, want) {
		t.Errorf("ls -p team = %v, want %v", got, want)
	}
	if got, want := listed("--profile", "personal"), sorted(boss, kid); !reflect.DeepEqual(got, want) {
		t.Errorf("ls --profile personal = %v, want %v", got, want)
	}
	if out := f.ok("ls", "-p", "personal"); !strings.Contains(out, "  Boss\n") || !strings.Contains(out, "└─ "+kid) || strings.Contains(out, "Lone") {
		t.Errorf("ls -p personal:\n%s", out)
	}
	if out := f.ok("ls", "-p", "nobody"); out != "No open tasks in profile nobody.\n" {
		t.Errorf("ls -p nobody = %q", out)
	}
}

// hc new --parent, hc link and hc unlink put a task under another one, and hc ls prints the tree.
func TestLinks(t *testing.T) {
	f := newFixture(t)
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "coordinate"})
	out := f.ok("new", "-t", "Child", "--parent", "abcd", "do it")
	child := strings.Fields(out)[0]
	f.ok("new", "-t", "Other", "do that")
	ls := f.ok("ls")
	// The tree hangs in the TASK column: the parent says how many tasks it drives, its child branches off.
	if !strings.Contains(ls, "\nabcd1234 ▾ 1 Running ") || !strings.Contains(ls, "\n└─ "+child+"  Backlog ") ||
		!strings.Contains(ls, "  Child\n") || !strings.Contains(ls, "  Other\n") {
		t.Errorf("ls does not nest the child:\n%s", ls)
	}
	if i, j := strings.Index(ls, "abcd1234 ▾ 1"), strings.Index(ls, "└─ "+child); i < 0 || j < i {
		t.Errorf("the child is not under its parent:\n%s", ls)
	}
	if out := f.ok("show", child); !strings.Contains(out, "  parent   abcd1234\n") {
		t.Errorf("show lacks the parent:\n%s", out)
	}
	if out := f.ok("unlink", child); out != child+"  now at the top of the board\n" {
		t.Errorf("unlink printed %q", out)
	}
	if out := f.ok("link", child, "abcd"); out != child+"  now under abcd1234\n" {
		t.Errorf("link printed %q", out)
	}
	if code, _, errOut := f.hc("link", "abcd", child); code == 0 || !strings.Contains(errOut, "cannot be under itself") {
		t.Errorf("a loop: %d %s", code, errOut)
	}
	// From inside the parent's session, self names it.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "abcd1234-s1")
	out = f.ok("new", "-t", "Mine", "--parent", "self", "mine")
	var detail api.Task
	if err := json.Unmarshal([]byte(f.ok("show", "--json", strings.Fields(out)[0])), &detail); err != nil || detail.Parent != "abcd1234-s1" {
		t.Errorf("--parent self: %+v %v", detail.Parent, err)
	}
}

// hc inbox lists what a task heard from the tasks it drives, and what waits to be said.
func TestInbox(t *testing.T) {
	f := newFixture(t)
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "coordinate"})
	if out := f.ok("inbox", "abcd"); out != "Nothing from the tasks under abcd1234 yet.\n" {
		t.Errorf("empty inbox: %q", out)
	}
	child := strings.Fields(f.ok("new", "-t", "Child", "--parent", "abcd", "do it"))[0]
	f.ok("move", child, "review")
	out := f.ok("inbox", "abcd")
	if !strings.HasPrefix(out, "waiting ") || !strings.Contains(out, child+"  Child: is in Review: Moved by your user\n") {
		t.Errorf("inbox = %q", out)
	}
	if code, _, errOut := f.hc("inbox"); code == 0 || !strings.Contains(errOut, "self names the task") {
		t.Errorf("inbox outside a session: %d %s", code, errOut)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "abcd1234-s1")
	if got := f.ok("inbox"); got != out {
		t.Errorf("inbox from the parent's session = %q", got)
	}
}

// hc team shows the tasks under a task, where each stands, and what waits on you among them.
func TestTeam(t *testing.T) {
	f := newFixture(t)
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "coordinate"})
	if out := f.ok("team", "abcd"); !strings.Contains(out, "No task under it. Put one there with: hc new --parent abcd1234") {
		t.Errorf("an empty team: %q", out)
	}
	child := strings.Fields(f.ok("new", "-t", "Child", "--parent", "abcd", "do it"))[0]
	grandchild := strings.Fields(f.ok("new", "-t", "Grandchild", "--parent", child, "do that"))[0]
	f.ok("move", grandchild, "review")
	path := strings.TrimSpace(f.ok("handoff", "path", child))
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("## Status\nHalfway.\n## Waiting\n- on you: a go\n## Queue\n- [x] one\n- [ ] two\n"), 0o644)
	out := f.ok("team", "abcd")
	for _, piece := range []string{
		"abcd1234  Running  coordinate\n",
		"Waits on you\n  " + child + "  Child                           a go\n  " + grandchild + "  Grandchild                      in Review: Moved by you\n",
		"\n" + child + " ▾ 1  Backlog    ", "s  1 open, 1 done    Child                                     Halfway.\n",
		"\n└─ " + grandchild + "   Review     ", "s  -                 Grandchild                                Moved by you\n",
	} {
		if !strings.Contains(out, piece) {
			t.Errorf("team lacks %q:\n%s", piece, out)
		}
	}
	// From inside the coordinator's session, it is the default.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "abcd1234-s1")
	if got := f.ok("team"); got != out {
		t.Errorf("team from the session = %q", got)
	}
	var team api.Team
	if err := json.Unmarshal([]byte(f.ok("team", "--json")), &team); err != nil || len(team.Members) != 2 || team.Members[1].Depth != 1 {
		t.Errorf("--json: %+v %v", team, err)
	}
	// rm takes the tasks under it along, and says how many.
	if out := f.ok("rm", "abcd"); out != "deleted abcd1234 with 2 tasks under it\n" {
		t.Errorf("rm of a parent printed %q", out)
	}
	if out := f.ok("ls"); strings.Contains(out, "Child") {
		t.Errorf("a child outlived its parent:\n%s", out)
	}
}

// hc handoff prints a task's handoff, init writes the template, path says where it goes; show sums it up.
func TestHandoff(t *testing.T) {
	f := newFixture(t)
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "fix it"})
	path := strings.TrimSpace(f.ok("handoff", "path", "abcd"))
	if !strings.HasSuffix(path, "/handoff/abcd1234-s1.md") {
		t.Errorf("path = %q", path)
	}
	if out := f.ok("handoff", "abcd"); !strings.HasPrefix(out, "No handoff yet. Write one at "+path) {
		t.Errorf("no handoff: %q", out)
	}
	if out := f.ok("handoff", "init", "abcd"); out != path+"\n" {
		t.Errorf("init printed %q", out)
	}
	os.WriteFile(path, []byte("# Handoff\n## Status\nHalfway.\n## Waiting\n- on you: a go\n"), 0o644)
	if out := f.ok("handoff", "abcd"); out != "# Handoff\n## Status\nHalfway.\n## Waiting\n- on you: a go\n" {
		t.Errorf("handoff = %q", out)
	}
	out := f.ok("show", "abcd")
	for _, piece := range []string{"\n  handoff  " + path + ", written ", "\n    status   Halfway.\n    waits    on you: a go\n"} {
		if !strings.Contains(out, piece) {
			t.Errorf("show lacks %q:\n%s", piece, out)
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "abcd1234-s1")
	if got := strings.TrimSpace(f.ok("handoff", "path")); got != path {
		t.Errorf("path from the task's session = %q", got)
	}
	// A reset between two turns needs the prompt on screen; the stand-in tmux shows none.
	f.hook("Stop", "abcd1234-s1", "%1", map[string]any{"last_assistant_message": "Done."})
	if code, _, errOut := f.hc("reset", "abcd"); code == 0 || !strings.Contains(errOut, "prompt is not empty") {
		t.Errorf("reset: %d %s", code, errOut)
	}
}

func TestShow(t *testing.T) {
	f := newFixture(t)
	transcript := filepath.Join(f.tmp, "s1.jsonl")
	os.WriteFile(transcript, []byte(`{"type": "user", "message": {"content": "fix it\nplease"}}
{"type": "assistant", "message": {"id": "m1", "usage": {"input_tokens": 1500, "output_tokens": 20}, "content": [{"type": "text", "text": "Done."}, {"type": "tool_use", "name": "Bash", "input": {"command": "ls"}}]}}
`), 0o644)
	f.hook("UserPromptSubmit", "abcd1234-s1", "%1", map[string]any{"prompt": "fix it", "transcript_path": transcript})
	f.hook("Stop", "abcd1234-s1", "%1", map[string]any{"last_assistant_message": "Ship it?"})
	out := f.ok("show", "abcd", "-n", "2")
	for _, piece := range []string{
		"fix it\n\n  task     abcd1234-s1\n  state    Needs me\n", "  profile  team\n  model    default\n  effort   default\n  persona  -\n  resume   claude-team --resume abcd1234-s1\n",
		"  context  1.5k of 200k (1%)\n", "  tokens   in 1.5k  out 20  cache read 0  cache write 0\n", "\n  needs you: Ship it?\n",
		"\nyou   | fix it\n      | please\nagent | Done.\ntool  | $ ls\n",
	} {
		if !strings.Contains(out, piece) {
			t.Errorf("show lacks %q:\n%s", piece, out)
		}
	}
	// Your last prompt stays, with what is left out between it and the turns asked for.
	if out := f.ok("show", "abcd", "-n", "1"); !strings.Contains(out, "\nyou   | fix it\n      | please\n      | … 1 turn …\ntool  | $ ls\n") {
		t.Errorf("-n 1 does not keep the prompt:\n%s", out)
	}
	if out := f.ok("show", "abcd", "-n", "0"); strings.Contains(out, " | ") {
		t.Errorf("-n 0 printed turns:\n%s", out)
	}
	if out := f.ok("show", "abcd", "--turns=9"); !strings.Contains(out, "you   | fix it\n      | please\n") {
		t.Errorf("a turn of several lines is not indented:\n%s", out)
	}
	var detail api.Task
	if err := json.Unmarshal([]byte(f.ok("show", "--json", "abcd")), &detail); err != nil || detail.ID != "abcd1234-s1" || len(detail.Log) != 3 {
		t.Errorf("show --json = %+v, %v", detail, err)
	}
	if code, _, errOut := f.hc("show", "zzzz"); code != 1 || errOut != "hc: No task matches 'zzzz'\n" {
		t.Errorf("an unknown task gave %d %q", code, errOut)
	}
}

func TestNewDir(t *testing.T) {
	f := newFixture(t)
	workdir := filepath.Join(f.tmp, "code")
	if err := os.WriteFile(os.Getenv("HC_CONFIG"), []byte("workdir = \""+workdir+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	answer := false
	saved := confirmCreate
	confirmCreate = func(e *env, dir string) bool { return answer }
	t.Cleanup(func() { confirmCreate = saved })

	// A missing folder is refused when the prompt says no.
	if code, _, errOut := f.hc("new", "-C", "myidea", "do it"); code != 1 || !strings.Contains(errOut, "does not exist") {
		t.Errorf("refused create gave %d %q", code, errOut)
	}
	// A bare name goes under workdir and the folder is created on yes.
	answer = true
	out := f.ok("new", "-C", "myidea", "do it")
	short := strings.Fields(out)[0]
	want := filepath.Join(workdir, "myidea")
	if task, _ := f.st.Resolve(short); task == nil || task.Cwd != want {
		t.Errorf("task = %+v, want cwd %s", task, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Errorf("%s was not created: %v", want, err)
	}
	// An existing folder asks nothing, even when the prompt would say no.
	answer = false
	out = f.ok("new", "-C", "myidea", "again")
	if task, _ := f.st.Resolve(strings.Fields(out)[0]); task == nil || task.Cwd != want {
		t.Errorf("existing folder: task = %+v", task)
	}
	// A path to a file is refused.
	file := filepath.Join(f.tmp, "afile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.hc("new", "-C", file, "do it"); code != 1 || !strings.Contains(errOut, "not a directory") {
		t.Errorf("file dir gave %d %q", code, errOut)
	}
}

func TestSchedule(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("schedule"); !strings.Contains(out, "No schedules") {
		t.Errorf("empty list = %q", out)
	}
	if code, _, _ := f.hc("schedule", "add", "summarise the commits"); code != 2 {
		t.Error("add without --at was accepted")
	}
	out := f.ok("schedule", "add", "--at", "8:00", "--days", "weekdays", "--catch-up", "-t", "Standup", "-C", f.tmp, "summarise", "the", "commits")
	short := strings.Fields(out)[0]
	if !strings.Contains(out, "Standup  next run ") {
		t.Errorf("add printed %q", out)
	}
	list := f.ok("schedule", "ls")
	if !strings.Contains(list, short+"  Standup") || !strings.Contains(list, "08:00 weekdays") || !strings.Contains(list, "yes      -     -      on") {
		t.Errorf("ls =\n%s", list)
	}
	if out := f.ok("schedule", "pause", short); out != short+"  paused\n" {
		t.Errorf("pause printed %q", out)
	}
	if !strings.Contains(f.ok("schedule"), "paused") {
		t.Error("ls does not show the pause")
	}
	f.ok("schedule", "resume", short)
	if out := f.ok("schedule", "run", short); !strings.HasPrefix(out, short+"  started task ") {
		t.Errorf("run printed %q", out)
	}
	if !strings.Contains(f.ok("schedule"), "Running") {
		t.Error("ls does not show how the last run is going")
	}
	if code, _, errOut := f.hc("schedule", "frob"); code != 2 || !strings.Contains(errOut, "not one of") {
		t.Errorf("an unknown action gave %d %q", code, errOut)
	}
	if out := f.ok("schedule", "rm", short); !strings.HasPrefix(out, "deleted "+short) {
		t.Errorf("rm printed %q", out)
	}
	for _, bad := range [][]string{{"--at", "8:00", "--cron", "* * * * *", "x"}, {"--cron", "* * * * *", "--days", "weekdays", "x"},
		{"--at", "0 9 * * *", "--days", "weekdays", "x"}} {
		if code, _, _ := f.hc(append([]string{"schedule", "add"}, bad...)...); code != 2 {
			t.Errorf("add %v was accepted", bad)
		}
	}
	f.ok("schedule", "add", "--cron", "*/15 * * * *", "-t", "Triage", "sort", "new", "issues")
	if list := f.ok("schedule", "ls"); !strings.Contains(list, "Triage                   */15 * * * * -") {
		t.Errorf("ls =\n%s", list)
	}
}

func TestActions(t *testing.T) {
	f := newFixture(t)
	out := f.ok("new", "-t", "A title", "-C", f.tmp, "do", "the", "thing")
	short := strings.Fields(out)[0]
	if !strings.HasSuffix(out, "  Backlog  A title\n") || len(short) != 8 {
		t.Errorf("new printed %q", out)
	}
	if task, _ := f.st.Resolve(short); task == nil || task.Prompt != "do the thing" || task.Cwd != f.tmp {
		t.Errorf("task = %+v", task)
	}
	if out := f.ok("start", short); out != short+"  started in tmux pane %101\n" {
		t.Errorf("start printed %q", out)
	}
	if out := f.ok("reply", short, "hello", "there"); out != short+"  message delivered\n" || !reflect.DeepEqual(f.tmux.sent, []string{"%101|hello there"}) {
		t.Errorf("reply printed %q and sent %v", out, f.tmux.sent)
	}
	if out := f.ok("screen", short); out != "the screen\n" {
		t.Errorf("screen printed %q", out)
	}
	if out := f.ok("keys", short, "Down", "Enter"); out != "the screen\n" {
		t.Errorf("keys printed %q", out)
	}
	if code, _, errOut := f.hc("keys", short, "C-c"); code != 1 || !strings.Contains(errOut, "Keys must be chosen from") {
		t.Errorf("a refused key gave %d %q", code, errOut)
	}
	if out := f.ok("move", short, "done"); out != short+"  Done  A title\n" {
		t.Errorf("move printed %q", out)
	}
	if out := f.ok("move", short, "needs", "me"); out != short+"  Needs me  A title\n" { // the shown name works too, unquoted
		t.Errorf("move by name printed %q", out)
	}
	if out := f.ok("move", short, "DONE"); out != short+"  Done  A title\n" {
		t.Errorf("move in caps printed %q", out)
	}
	if code, _, errOut := f.hc("move", short, "archived"); code != 2 || !strings.Contains(errOut, "Known: Backlog, Running, Needs me") {
		t.Errorf("an unknown state gave %d %q", code, errOut)
	}
	if out := f.ok("rm", short); out != "deleted "+short+"\n" {
		t.Errorf("rm printed %q", out)
	}
	// A task started on the spot, with a prompt that looks like an option.
	if out := f.ok("new", "-s", "--", "--help", "me"); !strings.Contains(out, "  Running  --help me\n") {
		t.Errorf("new -s printed %q", out)
	}
	for _, bad := range [][]string{{"move", short}, {"show"}, {"rm", "a", "b"}, {"nope"}, {"ls", "--nope"}} {
		if code, _, errOut := f.hc(bad...); code != 2 || errOut == "" {
			t.Errorf("hc %v exited %d: %q", bad, code, errOut)
		}
	}
}

func TestRmKillAndOrphans(t *testing.T) {
	f := newFixture(t)
	f.ok("new", "-s", "-C", f.tmp, "first")
	f.ok("new", "-s", "-C", f.tmp, "second")
	if out := f.ok("ls", "--orphans"); out != "No session of the board's tmux is without a task\n" {
		t.Errorf("ls --orphans printed %q", out)
	}
	tasks, _ := f.st.Tasks("ORDER BY created_at")
	first, second := tasks[0].ID[:8], tasks[1].ID[:8]
	if out := f.ok("rm", first); out != "deleted "+first+"\n" {
		t.Errorf("rm printed %q", out)
	}
	// Its session runs on, for no task: hc ls says so, and hc ls --orphans lists it.
	if out := f.ok("ls"); !strings.HasSuffix(out, "\n1 session of the board's tmux without a task: hc ls --orphans\n") {
		t.Errorf("ls printed %q", out)
	}
	if out := f.ok("ls", "--orphans"); !strings.Contains(out, "%101 ") || !strings.Contains(out, "hc rm --orphans ends them") {
		t.Errorf("ls --orphans printed %q", out)
	}
	if out := f.ok("rm", "--kill", second); out != "deleted "+second+", 1 session ended\n" || f.tmux.panes["%102"] {
		t.Errorf("rm --kill printed %q, panes %v", out, f.tmux.panes)
	}
	if out := f.ok("rm", "--orphans"); !strings.HasPrefix(out, "ended %101 ") || f.tmux.panes["%101"] {
		t.Errorf("rm --orphans printed %q, panes %v", out, f.tmux.panes)
	}
	for _, bad := range [][]string{{"rm"}, {"rm", "--orphans", first}, {"rm", "--orphans", "--kill"}} {
		if code, _, errOut := f.hc(bad...); code != 2 || errOut == "" {
			t.Errorf("hc %v exited %d: %q", bad, code, errOut)
		}
	}
}

func TestAskAndOpen(t *testing.T) {
	f := newFixture(t)
	transcript := filepath.Join(f.tmp, "s1.jsonl")
	os.WriteFile(transcript, []byte(`{"type": "user", "message": {"content": "fix it"}}`+"\n"), 0o644)
	f.hook("UserPromptSubmit", "s1", "%1", map[string]any{"prompt": "fix it", "transcript_path": transcript})
	f.srv.Ask = func(launcher, model, prompt, cwd string) (string, error) {
		if !strings.HasSuffix(prompt, "Question: what is left?") {
			t.Errorf("prompt = %q", prompt)
		}
		return "All good.", nil
	}
	if out := f.ok("ask", "s1", "what", "is", "left?"); out != "All good.\n" {
		t.Errorf("ask printed %q", out)
	}
	var opened string
	oldOpen, oldWSL := openBrowser, inWSL
	defer func() { openBrowser, inWSL = oldOpen, oldWSL }()
	openBrowser = func(url string) error { opened = url; return nil }
	inWSL = func() bool { return false }
	// A browser that runs as you gets in as it is: no code goes on the opener's command line.
	if out := f.ok("open"); out != f.url+"\n" || opened != f.url {
		t.Fatalf("open printed %q and opened %q", out, opened)
	}
	// In WSL, it opens the board logged in: the address carries a code that pairs this browser, once.
	inWSL = func() bool { return true }
	out := f.ok("open")
	code, found := strings.CutPrefix(opened, f.url+"/#login=")
	if out != f.url+"\n" || !found || len(code) != 9 {
		t.Fatalf("open printed %q and opened %q", out, opened)
	}
	req, _ := http.NewRequest("POST", f.url+"/api/pair", strings.NewReader(`{"code": "`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Set-Cookie"), "hc_device=") {
		t.Fatalf("login: %v %v", resp, err)
	}
	resp.Body.Close()
	// No browser opens, in WSL or not: the address to log in with is printed.
	openBrowser = func(url string) error { opened = url; return errors.New("no opener") }
	for _, wsl := range []bool{true, false} {
		inWSL = func() bool { return wsl }
		if out := f.ok("open"); !strings.HasPrefix(out, "Open this address within a minute to log in: "+f.url+"/#login=") {
			t.Errorf("open without a browser, wsl %v, printed %q", wsl, out)
		}
	}
}

func TestLimits(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("limits"); !strings.Contains(out, "No limits reported yet") {
		t.Errorf("limits printed %q", out)
	}
	// Half of the window used in its first hour: at that pace it runs out before it resets.
	status := fmt.Sprintf(`{"rate_limits": {"five_hour": {"used_percentage": 50, "resets_at": %d}}}`, time.Now().Unix()+4*3600)
	req, _ := http.NewRequest("POST", f.url+"/api/status", strings.NewReader(status))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+config.ReadToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
	out := f.ok("limits")
	if !strings.HasPrefix(out, "team       5h  [##########          ]  50%  resets in 3h59") || !strings.Contains(out, "   ! team 5h limit in about ") {
		t.Errorf("limits printed %q", out)
	}
	f.hook("UserPromptSubmit", "s1", "", map[string]any{"prompt": "x"})
	if ls := f.ok("ls"); !strings.HasSuffix(ls, "\n\n"+out) {
		t.Errorf("ls does not end with the limits:\n%s", ls)
	}
}

func TestReview(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("review"); !strings.HasPrefix(out, "Nothing waits on you in Review.\n\nLast 7 days: ") {
		t.Errorf("empty queue printed %q", out)
	}
	f.hook("UserPromptSubmit", "rev00001", "", map[string]any{"prompt": "title rev00001", "cwd": f.tmp})
	f.hook("Stop", "rev00001", "", map[string]any{"last_assistant_message": "Done."})
	f.ok("move", "rev00001", "Review") // a plain folder finishes in Done
	lines := strings.Split(f.ok("review"), "\n")
	want := []string{"TASK", "WAITED", "REPO", "BRANCH", "CHANGE", "TESTS", "DELIVERY", "REVIEWER", "TITLE"}
	if !reflect.DeepEqual(strings.Fields(lines[0]), want) || !strings.HasPrefix(lines[1], "rev00001 ") ||
		!strings.HasSuffix(lines[1], "  title rev00001") || !strings.HasPrefix(lines[3], "Last 7 days: ") {
		t.Errorf("review printed:\n%s", strings.Join(lines, "\n"))
	}
	if strings.Index(lines[0], "TITLE") != strings.Index(lines[1], "title") {
		t.Errorf("columns are not aligned:\n%s", strings.Join(lines, "\n"))
	}
	var queue api.Review
	if err := json.Unmarshal([]byte(f.ok("review", "--json")), &queue); err != nil || len(queue.Items) != 1 {
		t.Errorf("review --json gave %+v, %v", queue, err)
	}
}

func TestAttach(t *testing.T) {
	f := newFixture(t)
	var ran [][]string
	old, oldAttach := execProgram, runAttach
	defer func() { execProgram, runAttach = old, oldAttach }()
	execProgram = func(argv, environ []string) error {
		for _, kv := range environ {
			if strings.HasPrefix(kv, "TMUX=") || (strings.HasPrefix(kv, "HC_TASK=") && kv != "HC_TASK=") {
				argv = append(argv, kv)
			}
		}
		ran = append(ran, argv)
		return nil
	}
	runAttach = execProgram
	t.Setenv("TMUX", "/tmp/outer,1,0")

	// In the board's own tmux: the session is started, then this terminal attaches to it.
	out := f.ok("new", "-C", f.tmp, "do it")
	short := strings.Fields(out)[0]
	f.ok("attach", short)
	socket := f.cfg.TmuxSocket()
	want := tmux.AttachCommand("%101", socket, keys.Map{})
	if len(ran) != 1 || !reflect.DeepEqual(ran[0], want) { // TMUX is not passed on
		t.Fatalf("attach ran %v, want %v", ran, want)
	}

	// In your own tmux: the daemon switches your client to the pane.
	f.hook("UserPromptSubmit", "mine0001", "%1", map[string]any{"prompt": "x"})
	if out := f.ok("attach", "mine"); out != "mine0001  switched tmux to pane %1\n" || len(ran) != 1 {
		t.Errorf("attach printed %q, ran %v", out, ran)
	}

	// Without the board's tmux and without a live session: this terminal resumes the session itself.
	f.cfg.PrivateTmux = false
	delete(f.tmux.panes, "%1")
	f.ok("attach", "mine")
	if want := []string{"/bin/sh", "-c", "claude-team --session-id mine0001", "TMUX=/tmp/outer,1,0", "HC_TASK=mine0001"}; !reflect.DeepEqual(ran[len(ran)-1], want) {
		t.Errorf("attach ran %v, want %v", ran[len(ran)-1], want)
	}
}

func TestSwitch(t *testing.T) {
	f := newFixture(t)
	var ran [][]string
	var replaced []string
	var current string
	var pick *api.Task
	var told []string
	oldAttach, oldSwitch, oldReplace, oldTell := runAttach, runSwitch, replaceClient, tellClient
	defer func() { runAttach, runSwitch, replaceClient, tellClient = oldAttach, oldSwitch, oldReplace, oldTell }()
	tellClient = func(client, text string) error {
		told = append(told, client+" "+text)
		return nil
	}
	runAttach = func(argv, environ []string) error { ran = append(ran, argv); return nil }
	runSwitch = func(c *client.Client, theme string, _ keys.Map, from string) (*api.Task, error) {
		current = from
		return pick, nil
	}
	replaceClient = func(client, command string) error {
		replaced = append(replaced, client+" "+command)
		return nil
	}

	short := strings.Fields(f.ok("new", "-C", f.tmp, "do it"))[0]
	task, err := client.New(f.url).Task(short)
	if err != nil {
		t.Fatal(err)
	}

	// Closed without a pick: nothing happens.
	t.Setenv("HC_TASK", "from0001")
	f.ok("switch")
	if current != "from0001" || len(ran)+len(replaced) != 0 {
		t.Errorf("a closed switcher, from %q: ran %v, replaced %v", current, ran, replaced)
	}

	// From a terminal: it enters the task picked, as hc attach does, and notes it as seen.
	pick = &task
	f.ok("switch")
	if want := tmux.AttachCommand("%101", f.cfg.TmuxSocket(), keys.Map{}); len(ran) != 1 || !reflect.DeepEqual(ran[0], want) {
		t.Errorf("switch ran %v, want %v", ran, want)
	}
	if seen, _ := f.st.Task(task.ID); seen.SeenAt == 0 {
		t.Error("the task entered is not seen")
	}

	// In a popup over a session of the board's tmux: the terminal the key came from moves to the task's
	// session, in the same tmux.
	var switched []string
	oldSwitchClient := switchClient
	defer func() { switchClient = oldSwitchClient }()
	switchClient = func(client, pane string) error {
		switched = append(switched, client+" "+pane)
		return nil
	}
	t.Setenv("HC_CLIENT", "/dev/ttys042")
	f.ok("switch", "--popup")
	if want := []string{"/dev/ttys042 %101"}; len(ran)+len(replaced) != 1 || !reflect.DeepEqual(switched, want) {
		t.Errorf("switch --popup switched %q, want %q (ran %v, replaced %q)", switched, want, ran, replaced)
	}

	// Ctrl-^ from the only task entered: there is none to go back to, and it says so on that terminal.
	t.Setenv("HC_TASK", task.ID)
	f.ok("switch", "--last")
	if want := []string{"/dev/ttys042 hc: no task entered before this one"}; len(switched) != 1 || !reflect.DeepEqual(told, want) {
		t.Errorf("switch --last with no other task: told %q, switched %q", told, switched)
	}

	// Once you entered another, it goes straight back to the task entered before, without the switcher,
	// and notes it as entered: pressed again, it comes back.
	other := strings.Fields(f.ok("new", "-C", f.tmp, "do that"))[0]
	otherTask, err := client.New(f.url).Task(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.SeeTask(otherTask.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TASK", otherTask.ID)
	current = ""
	f.ok("switch", "--last")
	if want := "/dev/ttys042 %101"; len(switched) != 2 || switched[1] != want || current != "" {
		t.Errorf("switch --last switched %q, want %q", switched, want)
	}
	board, err := client.New(f.url).Board()
	if err != nil {
		t.Fatal(err)
	}
	if back := tui.Previous(board.Tasks, task.ID); back == nil || back.ID != otherTask.ID {
		t.Errorf("after the switch, Ctrl-^ would go to %v, want %s", back, otherTask.ID)
	}

	// A task with no session in the board's tmux: a new attach takes the terminal over, drawn on the
	// terminal itself.
	delete(f.tmux.panes, "%101")
	f.ok("switch", "--last")
	exe, _ := os.Executable()
	if want := []string{"/dev/ttys042 /bin/sh -c " + sh.Quote("exec "+sh.Quote(exe)+" attach "+task.ID+" 1<>/dev/tty")}; len(switched) != 2 || !reflect.DeepEqual(replaced, want) {
		t.Errorf("switch --last to a task not live replaced the client with %q, want %q (switched %q)", replaced, want, switched)
	}

	// Without the terminal the key came from, it would guess one, maybe another terminal: it refuses.
	t.Setenv("HC_CLIENT", "")
	for _, flag := range []string{"--popup", "--last"} {
		if code, _, stderr := f.hc("switch", flag); code == 0 || !strings.Contains(stderr, "Ctrl-\\") || len(replaced)+len(switched) != 3 {
			t.Errorf("switch %s without HC_CLIENT: exit %d, %q, replaced %q", flag, code, stderr, replaced)
		}
	}
}

// Ctrl-\ pressed again while a switch hands the terminal over is dropped, not a crash of hc attach.
func TestAttachDropsAQuit(t *testing.T) {
	f := newFixture(t)
	old := runAttach
	defer func() { runAttach = old }()
	runAttach = func(argv, environ []string) error {
		if err := syscall.Kill(os.Getpid(), syscall.SIGQUIT); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond) // a quit not caught dumps the goroutines and ends the test binary
		return nil
	}
	short := strings.Fields(f.ok("new", "-C", f.tmp, "do it"))[0]
	f.ok("attach", short)
}

// herdrAgents is a Herdr whose every server runs these agents, by pane.
type herdrAgents map[string]herdr.Agent

func (h herdrAgents) Agents(string) map[string]herdr.Agent    { return h }
func (h herdrAgents) Prompt(string, string, string) error     { return nil }
func (h herdrAgents) SendKeys(string, []string, string) error { return nil }
func (h herdrAgents) Capture(string, string) string           { return "" }
func (h herdrAgents) Focus(string, string) error              { return nil }

func TestAttachToASessionInHerdr(t *testing.T) {
	f := newFixture(t)
	f.srv.Herdr = herdrAgents{"w1:p2": {Session: "herd0001"}}
	var ran []string
	old := runHerdrAttach
	defer func() { runHerdrAttach = old }()
	runHerdrAttach = func(argv []string, _ []keys.Key) error { ran = argv; return nil }
	socket := filepath.Join(f.tmp, "herdr.sock")
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "herd0001", "prompt": "x"})
	req, _ := http.NewRequest("POST", f.url+"/api/hook", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+config.ReadToken())
	req.Header.Set("X-Herdr-Pane", "w1:p2")
	req.Header.Set("X-Herdr-Socket", socket)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("hook: %v %v", resp, err)
	}
	f.ok("attach", "herd")
	if want := herdr.AttachCommand("w1:p2", config.RealPath(socket)); !reflect.DeepEqual(ran, want) {
		t.Errorf("attach ran %v, want %v", ran, want)
	}
}

func TestHooksAndConfig(t *testing.T) {
	f := newFixture(t)
	var block struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal([]byte(f.ok("hooks")), &block); err != nil || len(block.Hooks) != len(install.HookEvents) {
		t.Fatalf("hooks printed %d events, %v", len(block.Hooks), err)
	}
	script := block.Hooks["Stop"][0].Hooks[0].Command
	if info, err := os.Stat(script); err != nil || info.Mode()&0o111 == 0 || filepath.Base(script) != "hc-hook.sh" {
		t.Errorf("the hook script %s is not usable: %v", script, err)
	}

	profile := filepath.Join(f.tmp, "profile")
	t.Setenv("CLAUDE_CONFIG_DIR", profile)
	settings := filepath.Join(profile, "settings.json")
	if out := f.ok("hooks", "install"); out != "hooks installed in "+settings+"\nSessions started from now on report to the board.\n" {
		t.Errorf("install printed %q", out)
	}
	if out := f.ok("hooks", "install", "-c", profile, "-c", filepath.Join(f.tmp, "second")); !strings.HasPrefix(out, "hooks already in "+settings+"\nhooks installed in ") {
		t.Errorf("a second install printed %q", out)
	}
	if out := f.ok("hooks", "uninstall"); out != "hooks removed from "+settings+"\n" {
		t.Errorf("uninstall printed %q", out)
	}
	if raw, _ := os.ReadFile(settings); string(raw) != "{}\n" {
		t.Errorf("settings after uninstall = %q", raw)
	}
	os.WriteFile(settings, []byte("{ not json"), 0o644)
	if code, _, errOut := f.hc("hooks", "install"); code != 1 || !strings.Contains(errOut, "is not valid JSON") {
		t.Errorf("broken settings gave %d %q", code, errOut)
	}
	if code, _, errOut := f.hc("hooks", "remove"); code != 2 || !strings.Contains(errOut, "'remove' is not one of") {
		t.Errorf("an unknown action gave %d %q", code, errOut)
	}

	path := filepath.Join(f.tmp, "config.toml")
	if out := f.ok("config", "init"); out != "wrote "+path+"\n" {
		t.Errorf("config printed %q", out)
	}
	if out := f.ok("config"); out != "kept the existing "+path+"\n" {
		t.Errorf("a second config printed %q", out)
	}
	if cfg, err := config.Load(path); err != nil || cfg.FirstProfile() != "default" || cfg.Port != 7337 {
		t.Errorf("the example config does not load: %v", err)
	}
}

func TestThemeDump(t *testing.T) {
	f := newFixture(t)
	out := f.ok("theme", "dump", "nord")
	if !strings.Contains(out, "accent      = \"#88C0D0\"\n") || !strings.Contains(out, "cursor_text = \"\"\n") {
		t.Errorf("theme dump printed %q", out)
	}
	if err := os.MkdirAll(config.ThemesDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config.ThemesDir(), "dusk.toml"), []byte("extends = \"nord\"\naccent = 214\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := f.ok("theme", "dump", "dusk"); got != strings.Replace(out, "#88C0D0", "214", 1) {
		t.Errorf("the dump of a user's theme is %q", got)
	}
	var stdout, stderr strings.Builder
	if code := Main([]string{"theme", "dump", "plasma"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), `unknown theme "plasma"`) {
		t.Errorf("an unknown theme: %d %q", code, stderr.String())
	}
	if code := Main([]string{"theme", "show", "nord"}, &stdout, &stderr); code != 2 {
		t.Errorf("an unknown action exits %d, want 2", code)
	}
}

func TestServiceStatusAndAMissingDaemon(t *testing.T) {
	f := newFixture(t)
	out := f.ok("service")
	if !strings.Contains(out, "daemon   hc ") || !strings.Contains(out, " at "+f.url+"\n") {
		t.Errorf("service printed %q", out)
	}
	// Installing over a daemon that something else started would leave two fighting for the port.
	if code, _, errOut := f.hc("service", "install"); code != 1 || !strings.Contains(errOut, "A daemon already runs") {
		if _, err := install.Manager(); err == nil {
			t.Errorf("service install gave %d %q", code, errOut)
		}
	}

	// A daemon that refuses this hc still runs: installing would replace it all the same.
	token := f.srv.Token
	f.srv.Token = "another"
	if code, _, errOut := f.hc("service", "install"); code != 1 || !strings.Contains(errOut, "A daemon already runs") {
		t.Errorf("service install over a refusing daemon gave %d %q", code, errOut)
	}
	f.srv.Token = token

	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	free := "http://" + listener.Addr().String()
	listener.Close()
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"--url", free, "ls"}, &stdout, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "hc: No daemon at "+free) {
		t.Errorf("a missing daemon gave %d %q", code, stderr.String())
	}
	stdout.Reset()
	if code := Main([]string{"--url=" + free, "service", "status"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "daemon   not running") {
		t.Errorf("status without a daemon gave %d %q", code, stdout.String())
	}
	if v := runningVersion(client.New(free)); v != "" {
		t.Errorf("a missing daemon has version %q", v)
	}
}

func TestVersionAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"--version"}, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "hc ") {
		t.Errorf("--version gave %d %q", code, stdout.String())
	}
	stdout.Reset()
	if code := Main([]string{"ls", "--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "-s, --sort VALUE") {
		t.Errorf("ls --help gave %d %q", code, stdout.String())
	}
	if code := Main([]string{"--nope"}, &stdout, &stderr); code != 2 {
		t.Errorf("an unknown option exited %d", code)
	}
}

func TestTimer(t *testing.T) {
	f := newFixture(t)
	short := strings.Fields(f.ok("new", "--timer", "10m", "-C", f.tmp, "triage"))[0]
	task, _ := f.st.Resolve(short)
	if left := task.EndsAt - store.Now(); left < 590 || left > 600 {
		t.Errorf("new --timer 10m left %v seconds", left)
	}
	if out := f.ok("ls"); !strings.Contains(out, " ⏱ ↻ ") || !regexp.MustCompile(` (10m|9m) -  +triage`).MatchString(out) || strings.Contains(out, "⏱ 1") || strings.Contains(out, "⏱ 9") {
		t.Errorf("ls does not show the timer:\n%s", out)
	}
	if out := f.ok("timer", short, "1h30m"); out != short+"  closes in 1h30\n" {
		t.Errorf("timer printed %q", out)
	}
	if out := f.ok("timer", short, "off"); out != short+"  no timer\n" {
		t.Errorf("timer off printed %q", out)
	}
	if task, _ := f.st.Resolve(short); task.EndsAt != 0 {
		t.Errorf("timer off left ends_at %v", task.EndsAt)
	}
	for _, bad := range [][]string{{"timer", short, "10"}, {"timer", short, "0s"}, {"timer", short, "-5m"}, {"timer", short, "8d"},
		{"timer", short, "200h"}, {"new", "--timer", "soon", "x"}, {"timer", short}} {
		if code, _, errOut := f.hc(bad...); code != 2 || errOut == "" {
			t.Errorf("hc %v: exit %d, %q", bad, code, errOut)
		}
	}
}

func TestScheduleTimer(t *testing.T) {
	f := newFixture(t)
	f.ok("schedule", "add", "--cron", "*/15 * * * *", "--timer", "10m", "-t", "Triage", "triage")
	all, _ := f.st.Schedules()
	if len(all) != 1 || all[0].Timer != 600 {
		t.Fatalf("schedules = %+v", all)
	}
	short := all[0].ID[:8]
	if out := f.ok("schedule"); !strings.Contains(out, "⏱ 10m Triage") {
		t.Errorf("ls does not show the timer:\n%s", out)
	}
	if out := f.ok("schedule", "timer", short, "5m"); out != short+"  each run closes after 5m\n" {
		t.Errorf("schedule timer printed %q", out)
	}
	if out := f.ok("schedule", "timer", short, "off"); out != short+"  its runs have no timer\n" {
		t.Errorf("schedule timer off printed %q", out)
	}
	for _, bad := range [][]string{{"schedule", "timer", short}, {"schedule", "timer", short, "soon"},
		{"schedule", "add", "--at", "08:00", "--timer", "0s", "x"}} {
		if code, _, errOut := f.hc(bad...); code != 2 || errOut == "" {
			t.Errorf("hc %v: exit %d, %q", bad, code, errOut)
		}
	}
}

func TestModelAndEffort(t *testing.T) {
	f := newFixture(t)
	short := strings.Fields(f.ok("new", "--model", "sonnet", "--effort", "low", "-C", f.tmp, "triage"))[0]
	if out := f.ok("show", short); !strings.Contains(out, "  model    sonnet\n  effort   low\n") ||
		!strings.Contains(out, "claude-team --model sonnet --effort low --session-id ") {
		t.Errorf("show does not tell the model and the effort:\n%s", out)
	}
	if out := f.ok("ls"); !strings.Contains(out, " sonnet low    ") {
		t.Errorf("ls does not show the model and the effort:\n%s", out)
	}

	f.ok("schedule", "add", "--cron", "*/15 * * * *", "--model", "haiku", "--effort", "low", "-t", "Triage", "triage")
	all, _ := f.st.Schedules()
	if len(all) != 1 || all[0].Model != "haiku" || all[0].Effort != "low" {
		t.Fatalf("schedules = %+v", all)
	}
	id := all[0].ID[:8]
	if out := f.ok("schedule"); !strings.Contains(out, "MODEL EFFORT") || !strings.Contains(out, "no       haiku low    on") {
		t.Errorf("ls does not show the model and the effort:\n%s", out)
	}
	if out := f.ok("schedule", "model", id, "claude-sonnet-4-5"); out != id+"  its runs start with model claude-sonnet-4-5\n" {
		t.Errorf("schedule model printed %q", out)
	}
	if out := f.ok("schedule"); !strings.Contains(out, "no       claude-sonnet-4-5 low    on") {
		t.Errorf("ls does not widen for a long model:\n%s", out)
	}
	if out := f.ok("schedule", "effort", id, "default"); out != id+"  its runs start with effort default\n" {
		t.Errorf("schedule effort default printed %q", out)
	}
	if all, _ := f.st.Schedules(); all[0].Effort != "" || all[0].Model != "claude-sonnet-4-5" {
		t.Errorf("schedule = %+v", all[0])
	}
	f.ok("schedule", "add", "--at", "08:00", "--model", "default", "--effort", "default", "-t", "Standup", "x")
	if all, _ := f.st.Schedules(); len(all) != 2 || all[1].Title != "Standup" || all[1].Model != "" || all[1].Effort != "" {
		t.Errorf("default was kept as a value: %+v", all)
	}
	for _, bad := range [][]string{{"schedule", "model", id}, {"schedule", "effort"}} {
		if code, _, errOut := f.hc(bad...); code != 2 || errOut == "" {
			t.Errorf("hc %v: exit %d, %q", bad, code, errOut)
		}
	}
	for _, bad := range [][]string{{"schedule", "effort", id, "huge"}, {"new", "--effort", "huge", "x"},
		{"new", "--model", "a b", "x"}, {"schedule", "add", "--at", "08:00", "--model", "-x", "y"}} {
		if code, _, errOut := f.hc(bad...); code != 1 || errOut == "" {
			t.Errorf("hc %v: exit %d, %q", bad, code, errOut)
		}
	}
}

// The daemon closes what an older hc left open to the other accounts of the computer.
func TestServeClosesTheStateToOthers(t *testing.T) {
	f := newFixture(t)
	state := config.StateDir()
	handoffs := filepath.Dir(f.cfg.HandoffPath("x"))
	for _, dir := range []string{state, handoffs} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		os.Chmod(dir, 0o755)
	}
	if err := os.WriteFile(install.LogPath(), []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}
	closeState(f.cfg)
	for path, want := range map[string]os.FileMode{state: 0o700, handoffs: 0o700, install.LogPath(): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info, err)
		}
	}
}

// hc config keys lists every action with the keys the config gives it, and tells a mistake with its line.
func TestConfigKeys(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(f.tmp, "config.toml")
	if err := os.WriteFile(path, []byte("[keys]\ndetach = [\"ctrl-q\", \"f2\"]\npin = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := f.ok("config", "keys")
	for _, want := range []string{"detach           ctrl-q f2 ", "attach           a ", "pin              - "} {
		if !strings.Contains(out, "\n"+want) {
			t.Errorf("hc config keys lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "\n"); n != len(keys.Bindings)+1 {
		t.Errorf("hc config keys prints %d lines for %d actions", n, len(keys.Bindings))
	}
	if err := os.WriteFile(path, []byte("[keys]\nattach = \"r\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := f.hc("config", "keys"); code != 1 || !strings.Contains(errOut, `line 2: "r" is the key of both attach and reply`) {
		t.Errorf("a bad config gave %d %q", code, errOut)
	}
}

// The texts of the command line name the keys of the config.
func TestTheHelpNamesTheKeysOfTheConfig(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("help"); !strings.Contains(out, "from this terminal; Ctrl-] comes back") {
		t.Errorf("hc help does not name the default key:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(f.tmp, "config.toml"), []byte("[keys]\ndetach = \"ctrl-q\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"help"}, {"attach", "--help"}} {
		if out := f.ok(args...); !strings.Contains(out, "from this terminal; Ctrl-q comes back") {
			t.Errorf("hc %v does not name the key of the config:\n%s", args, out)
		}
	}
}
