package server

import (
	"testing"

	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/transcript"
)

// sent lists who sent each message the board typed into a task, and what it typed.
func (f *fixture) sent(id string) []string {
	f.t.Helper()
	messages, err := f.st.Messages(id)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, m := range messages {
		out = append(out, m.Sender+" "+m.SenderTask+" "+m.Kind+" "+m.Text)
	}
	return out
}

// A message another task sends carries a label, so the session never reads it as its user's words.
func TestReplyNamesItsSender(t *testing.T) {
	f := newFixture(t)
	child := f.live()
	f.tmux.known["%2"] = true
	parent := f.hook("UserPromptSubmit", "s2", obj{"prompt": "coordinate"}, "X-Tmux-Pane", "%2")
	path := "/api/tasks/" + child + "/reply"

	// From the parent's session, the way hc reply sends it from a Bash tool call.
	out := f.ok(f.do("POST", path, obj{"text": "stop\nfor now"}, "X-HC-Session", "s2", "X-HC-Agent", "1"))
	eq(t, f.tmux.sent, []string{"%1|[from task s2] stop\nfor now|"})
	eq(t, out.str("last"), "From task s2: stop")
	// From a session the board started, known by the task id it put in the environment.
	f.ok(f.do("POST", path, obj{"text": "go"}, "X-HC-Task", parent, "X-HC-Agent", "1"))
	// An agent the board cannot place is still not you, whatever it claims.
	f.ok(f.do("POST", path, obj{"text": "hi"}, "X-HC-Agent", "1"))
	f.ok(f.do("POST", path, obj{"text": "hi"}, "X-HC-Session", "unknown", "X-HC-Task", "gone"))
	// You, on a board or at a terminal outside any session.
	out = f.ok(f.post(path, obj{"text": "carry on"}))
	eq(t, out.str("last"), "You: carry on")
	eq(t, f.tmux.sent[1:], []string{
		"%1|[from task s2] go|", "%1|[from an agent] hi|", "%1|[from an agent] hi|", "%1|carry on|",
	})

	// The answer to a question dialog carries it too, on its one line.
	f.hook("PreToolUse", "s1", obj{"tool_name": "AskUserQuestion", "tool_input": obj{"questions": []any{obj{"question": "A or B?"}}}})
	f.tmux.screen = "A or B?\n❯ 1. A\n  2. B\n  3. Type something.\n───\n  4. Chat about this\n"
	f.ok(f.do("POST", path, obj{"text": "both"}, "X-HC-Session", "s2"))
	eq(t, f.tmux.typed, []string{"%1|[from task s2] both"})

	eq(t, f.sent(child), []string{
		"task s2 message [from task s2] stop\nfor now",
		"task s2 message [from task s2] go",
		"agent  message [from an agent] hi",
		"agent  message [from an agent] hi",
		"you  message carry on",
		"task s2 answer [from task s2] both",
	})

	// With no terminal left, the message resumes the session as its next prompt, label and all.
	f.hook("Stop", "s1", obj{"last_assistant_message": "done"})
	f.hook("SessionEnd", "s1", nil)
	delete(f.tmux.known, "%1")
	f.ok(f.do("POST", path, obj{"text": "next"}, "X-HC-Session", "s2"))
	eq(t, shellWords(t, f.tmux.windows[0].Command), []string{"claude-personal", "--resume", "s1", "--", "[from task s2] next"})
}

// Keys carry no label and answer a permission prompt as you would: a session presses them only in the
// tasks it drives, at any depth. Words go between any two tasks.
func TestKeysOnlyInTheTasksASessionDrives(t *testing.T) {
	f := newFixture(t)
	grandchild := f.live()
	f.tmux.known["%2"], f.tmux.known["%3"] = true, true
	coordinator := f.hook("UserPromptSubmit", "s2", obj{"prompt": "coordinate"}, "X-Tmux-Pane", "%2")
	child := f.hook("UserPromptSubmit", "s3", obj{"prompt": "lead"}, "X-Tmux-Pane", "%3")
	for id, parent := range map[string]string{child: coordinator, grandchild: child} {
		if err := f.st.UpdateTask(id, store.Fields{"parent": parent}); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(target string, headers ...string) int {
		return f.do("POST", "/api/tasks/"+target+"/keys", obj{"keys": []any{"Enter"}}, headers...).status
	}
	// Down the tree, at any depth.
	eq(t, []int{keys(child, "X-HC-Session", "s2"), keys(grandchild, "X-HC-Session", "s2"), keys(grandchild, "X-HC-Task", child)},
		[]int{200, 200, 200})
	// Not up, not sideways, not into itself, nor from an agent the board cannot place.
	eq(t, []int{keys(coordinator, "X-HC-Session", "s3"), keys(child, "X-HC-Session", "s1"), keys(coordinator, "X-HC-Session", "s2"),
		keys(child, "X-HC-Agent", "1")}, []int{403, 403, 403, 403})
	// You, from no session.
	eq(t, keys(coordinator), 200)
	eq(t, f.tmux.pressed, []string{"%3|Enter", "%1|Enter", "%1|Enter", "%2|Enter"})
	eq(t, f.sent(grandchild), []string{"task " + coordinator + " keys Enter", "task " + child + " keys Enter"})
	// Words still go up and sideways.
	f.ok(f.do("POST", "/api/tasks/"+coordinator+"/reply", obj{"text": "done"}, "X-HC-Session", "s1"))

	// A session cannot take a task under itself to press its keys: it moves only itself, or what it drives.
	other := f.newTask(obj{"title": "yours"}).str("id")
	for _, h := range [][]string{{"X-HC-Session", "s2"}, {"X-HC-Agent", "1"}} {
		if res := f.do("PATCH", "/api/tasks/"+other, obj{"parent": coordinator}, h...); res.status != 403 {
			t.Errorf("%v took a task: %d %s", h, res.status, res.raw)
		}
	}
	eq(t, f.task(other).Parent, "")
	f.ok(f.do("PATCH", "/api/tasks/"+grandchild, obj{"parent": coordinator}, "X-HC-Session", "s2")) // it drives it
	f.ok(f.do("PATCH", "/api/tasks/"+coordinator, obj{"parent": other}, "X-HC-Session", "s2"))      // itself
	f.ok(f.patch("/api/tasks/"+other, obj{"parent": ""}))                                           // you
}

// A session ends only those of the tasks it drives: a refused delete leaves the task and its session as they are.
func TestDeleteEndsOnlyTheSessionsOfDrivenTasks(t *testing.T) {
	f := newPrivate(t)
	boss := f.newTask(obj{"start": true}).str("id")
	kid := f.newTask(obj{"start": true, "parent": boss}).str("id")
	grandkid := f.newTask(obj{"start": true, "parent": kid}).str("id")
	other := f.newTask(obj{"start": true}).str("id")
	kill := func(id string, headers ...string) int {
		return f.do("DELETE", "/api/tasks/"+id+"?kill=1", nil, headers...).status
	}
	// Not sideways, not up, not itself, nor from an agent the board cannot place.
	eq(t, []int{kill(other, "X-HC-Task", boss), kill(boss, "X-HC-Task", kid), kill(boss, "X-HC-Task", boss),
		kill(kid, "X-HC-Agent", "1")}, []int{403, 403, 403, 403})
	eq(t, []int{len(f.tmux.killed), f.count("tasks")}, []int{0, 4})
	// Down the tree, at any depth, and you.
	eq(t, []int{kill(grandkid, "X-HC-Task", boss), kill(kid, "X-HC-Task", boss), kill(other)}, []int{200, 200, 200})
	eq(t, []int{len(f.tmux.killed), f.count("tasks")}, []int{3, 1})
}

// A slash command runs as if you typed it, whatever label its arguments carry: a session sends one only to
// the tasks it drives, but /compact. A new task takes one with words, which carry the label.
func TestSlashCommandsGoToDrivenTasks(t *testing.T) {
	f := newFixture(t)
	child := f.live()
	f.tmux.known["%2"] = true
	parent := f.hook("UserPromptSubmit", "s2", obj{"prompt": "coordinate"}, "X-Tmux-Pane", "%2")
	path := "/api/tasks/" + child + "/reply"

	for _, headers := range [][]string{{"X-HC-Session", "s2"}, {"X-HC-Agent", "1"}} {
		for _, text := range []string{"/deploy", " /clear now"} {
			if res := f.do("POST", path, obj{"text": text}, headers...); res.status != 403 || res.str("error") == "" {
				t.Errorf("%v, %q: %d %s", headers, text, res.status, res.raw)
			}
		}
		if res := f.do("POST", "/api/tasks", obj{"title": "x", "prompt": " /deploy "}, headers...); res.status != 403 {
			t.Errorf("new task, %v: %d %s", headers, res.status, res.raw)
		}
	}
	f.ok(f.do("POST", path, obj{"text": "/compact"}, "X-HC-Session", "s2"))
	f.ok(f.post(path, obj{"text": "/deploy"}))
	// The parent sends any: it presses keys there already. A command keeps its place, the label goes
	// before its arguments.
	f.ok(f.patch("/api/tasks/"+child, obj{"parent": parent}))
	f.ok(f.do("POST", path, obj{"text": "/reviewer the branch"}, "X-HC-Session", "s2"))
	f.ok(f.do("POST", path, obj{"text": "/clear"}, "X-HC-Session", "s2"))
	eq(t, f.tmux.sent, []string{"%1|/compact|", "%1|/deploy|", "%1|/reviewer [from coordinator s2] the branch|", "%1|/clear|"})
	eq(t, f.sent(child), []string{"task s2 message /compact", "you  message /deploy",
		"task s2 message /reviewer [from coordinator s2] the branch", "task s2 message /clear"})
	// Its own new task takes a bare one; a task of no one's, a command with words only.
	f.ok(f.do("POST", "/api/tasks", obj{"title": "y", "prompt": "/deploy", "parent": parent}, "X-HC-Session", "s2"))
	f.ok(f.do("POST", "/api/tasks", obj{"title": "z", "prompt": "/deploy the branch"}, "X-HC-Session", "s2"))
}

// The board's last line for a task tells a prompt another task sent from yours.
func TestPromptOfAnotherTaskShowsItsSender(t *testing.T) {
	f := newFixture(t)
	id := f.hook("UserPromptSubmit", "s1", obj{"prompt": "[from coordinator 1a2b3c4d] build it"})
	eq(t, f.task(id).Last, "From coordinator 1a2b3c4d: build it")
}

// A task another agent adds starts on a labeled prompt; its title is the prompt's own words.
func TestNewTaskFromAnotherTask(t *testing.T) {
	f := newFixture(t)
	f.live()
	out := f.ok(f.do("POST", "/api/tasks", obj{"prompt": "fix the login\nand test it", "cwd": f.tmp}, "X-HC-Session", "s1"))
	id := out.str("id")
	eq(t, []any{out.str("title"), out.str("prompt")}, []any{"fix the login", "[from task s1] fix the login\nand test it"})
	eq(t, f.sent(id), []string{"task s1 message [from task s1] fix the login\nand test it"})
	// Yours stays as you typed it.
	out = f.newTask(obj{"prompt": "plain"})
	eq(t, out.str("prompt"), "plain")
	eq(t, len(f.sent(out.str("id"))), 0)
}

// The log names who sent each message the board typed; a label typed by hand stays yours.
func TestLogNamesTheSender(t *testing.T) {
	f := newFixture(t)
	id := f.live()
	f.tmux.known["%2"] = true
	f.hook("UserPromptSubmit", "s2", obj{"prompt": "coordinate"}, "X-Tmux-Pane", "%2")
	f.ok(f.do("POST", "/api/tasks/"+id+"/reply", obj{"text": "stop   here"}, "X-HC-Session", "s2"))
	f.srv.Log = func(paths []string, limit int) []transcript.Turn {
		return []transcript.Turn{
			{Who: "you", Text: "hello"},
			{Who: "you", Text: "[from task s2] stop here"},
			{Who: "you", Text: "[from task s2] I typed this myself"},
			{Who: "agent", Text: "[from task s2] stop here"},
		}
	}
	eq(t, f.get("/api/tasks/" + id).data["log"], []any{
		obj{"who": "you", "text": "hello"},
		obj{"who": "you", "text": "[from task s2] stop here", "from": "task s2"},
		obj{"who": "you", "text": "[from task s2] I typed this myself"},
		obj{"who": "agent", "text": "[from task s2] stop here", "html": "<p>[from task s2] stop here</p>\n"},
	})
}
