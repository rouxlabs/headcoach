package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/herdr"
)

// pidFile writes the pid file Claude Code keeps for a running session in a config dir.
func (f *fixture) pidFile(dir string, pid int, session string) {
	f.t.Helper()
	raw, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": session, "cwd": "/w", "status": "idle"})
	if err := os.WriteFile(filepath.Join(dir, "sessions", session+".json"), raw, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// deadPid is the id of a process that has exited.
func deadPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// waiting makes a task that waits on you, with a session of a config dir that started a while ago.
func (f *fixture) waiting(sid, dir string, headers ...string) string {
	f.t.Helper()
	id := f.hook("UserPromptSubmit", sid, obj{"prompt": "hello"}, append([]string{"X-Config-Dir", dir}, headers...)...)
	f.hook("Stop", sid, obj{"last_assistant_message": "Ship it?"}, "X-Config-Dir", dir)
	f.st.Exec("UPDATE sessions SET started_at = started_at - 600 WHERE session_id = ?", sid)
	return id
}

func (f *fixture) sweep() {
	f.t.Helper()
	if err := f.srv.Sweep(time.Now()); err != nil {
		f.t.Fatal(err)
	}
}

func TestSweepClosesTheSessionsWhoseProcessIsGone(t *testing.T) {
	f := newFixture(t)
	personal := filepath.Join(f.tmp, ".claude-personal")
	os.MkdirAll(filepath.Join(personal, "sessions"), 0o755)
	f.waiting("gone", personal)
	f.waiting("crashed", personal)
	f.pidFile(personal, deadPid(t), "crashed")
	f.waiting("running", personal)
	f.pidFile(personal, os.Getpid(), "running")
	// A session that names no config dir is Claude Code's default one.
	os.MkdirAll(filepath.Join(f.srv.ClaudeDir, "sessions"), 0o755)
	f.waiting("default", "")
	f.waiting("defaultRunning", "")
	f.pidFile(f.srv.ClaudeDir, os.Getpid(), "defaultRunning")
	f.sweep()
	for sid, live := range map[string]bool{"gone": false, "crashed": false, "running": true, "default": false, "defaultRunning": true} {
		eq(t, []any{sid, f.session(sid).Live}, []any{sid, live})
	}
	// Closing a session does what its SessionEnd would have done.
	eq(t, []string{f.task("gone").State, f.task("gone").Last}, []string{"parked", "Ship it?"})
	eq(t, f.task("running").State, "needs")
}

func TestSweepKeepsWhatItCannotTell(t *testing.T) {
	f := newFixture(t)
	personal := filepath.Join(f.tmp, ".claude-personal")
	os.MkdirAll(filepath.Join(personal, "sessions"), 0o755)
	// Too young to have written its pid file.
	f.hook("UserPromptSubmit", "young", obj{"prompt": "hello"}, "X-Config-Dir", personal)
	// A config dir where Claude Code writes no pid files, or has not for long.
	f.waiting("unwritten", filepath.Join(f.tmp, ".claude-team"))
	stale := filepath.Join(f.tmp, ".claude-old")
	os.MkdirAll(filepath.Join(stale, "sessions"), 0o755)
	old := time.Now().Add(-30 * 24 * time.Hour)
	os.Chtimes(filepath.Join(stale, "sessions"), old, old)
	f.waiting("stale", stale)
	// A tmux pane the board tracks still holds it.
	f.tmux.known["%1"] = true
	f.waiting("paned", personal, "X-Tmux-Pane", "%1")
	f.sweep()
	for _, sid := range []string{"young", "unwritten", "stale", "paned"} {
		eq(t, []any{sid, f.session(sid).Live}, []any{sid, true})
	}

	// A pane that a newer session took over no longer holds the old one.
	f.waiting("newer", personal, "X-Tmux-Pane", "%1")
	f.st.Exec("UPDATE sessions SET started_at = started_at + 300 WHERE session_id = 'newer'")
	f.sweep()
	eq(t, []bool{f.session("paned").Live, f.session("newer").Live}, []bool{false, true})
}

func TestSweepAsksHerdrWhereItsSessionsRun(t *testing.T) {
	f := newFixture(t)
	personal := filepath.Join(f.tmp, ".claude-personal")
	os.MkdirAll(filepath.Join(personal, "sessions"), 0o755)
	socket := filepath.Join(f.tmp, "herdr.sock")
	f.herdr.agents[socket] = map[string]herdr.Agent{"w1:p2": {Session: "inherdr", Cwd: "/w"}}
	f.waiting("inherdr", personal, "X-Herdr-Pane", "w1:p2", "X-Herdr-Socket", socket)
	// A probe sent from a pane that another session holds now.
	f.waiting("probe", personal, "X-Herdr-Pane", "w1:p2", "X-Herdr-Socket", socket)
	f.sweep()
	eq(t, []bool{f.session("inherdr").Live, f.session("probe").Live}, []bool{true, false})
}

func TestSweepHidesWhatStayedLongInDone(t *testing.T) {
	f := newFixture(t)
	old := f.newTask(nil).str("id")
	f.ok(f.patch("/api/tasks/"+old, obj{"state": "done"}))
	recent := f.newTask(nil).str("id")
	f.ok(f.patch("/api/tasks/"+recent, obj{"state": "done"}))
	f.st.Exec("UPDATE history SET at = at - 13 * 3600 WHERE task_id = ?", old)
	f.sweep()
	eq(t, []bool{f.task(old).Hidden, f.task(recent).Hidden}, []bool{true, false})
	// Shown again with h, it stays.
	f.ok(f.patch("/api/tasks/"+old, obj{"hidden": false}))
	f.sweep()
	eq(t, f.task(old).Hidden, false)
	// Zero turns it off.
	f.cfg.DoneHideAfter = 0
	f.st.Exec("UPDATE history SET at = at - 13 * 3600 WHERE task_id = ?", recent)
	f.sweep()
	eq(t, f.task(recent).Hidden, false)
}

func TestSweepDeletesTheBlankTasksNoSessionHolds(t *testing.T) {
	f := newFixture(t)
	f.tmux.known["%9"], f.tmux.known["%8"] = true, true
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "first"}, "X-Tmux-Pane", "%9")
	f.hook("SessionStart", "s2", obj{"source": "clear"}, "X-Tmux-Pane", "%9")
	f.hook("UserPromptSubmit", "s3", obj{"prompt": "other"}, "X-Tmux-Pane", "%8")
	f.hook("SessionStart", "s4", obj{"source": "clear"}, "X-Tmux-Pane", "%8")
	// One left from before the board deleted them: its session ended long ago.
	f.st.Exec("UPDATE sessions SET live = 0 WHERE session_id = 's2'")
	f.sweep()
	f.wantError(f.get("/api/tasks/s2"), 404)
	eq(t, f.task("s4").Title, "Cleared session")
}

func TestSweepTrustsARunningProcessOverAMuteTmux(t *testing.T) {
	f := newPrivate(t)
	personal := filepath.Join(f.tmp, ".claude-personal")
	os.MkdirAll(filepath.Join(personal, "sessions"), 0o755)
	// The board's tmux lists no pane, as when list-panes times out.
	f.waiting("held", personal, "X-Tmux-Pane", "%3", "X-Tmux-Socket", f.cfg.TmuxSocket())
	f.pidFile(personal, os.Getpid(), "held")
	f.sweep()
	eq(t, []any{f.session("held").Live, f.task("held").State}, []any{true, "needs"})

	os.Remove(filepath.Join(personal, "sessions", "held.json"))
	f.sweep()
	eq(t, f.session("held").Live, false)
}

func TestSweepKeepsAClearedTaskThatRanWithoutItsFirstPrompt(t *testing.T) {
	f := newFixture(t)
	f.tmux.known["%9"] = true
	f.hook("UserPromptSubmit", "s1", obj{"prompt": "first"}, "X-Tmux-Pane", "%9")
	f.hook("SessionStart", "s2", obj{"source": "clear"}, "X-Tmux-Pane", "%9")
	// Its first prompt got lost, as during a restart of the daemon, but its turn ended on a question.
	f.hook("Stop", "s2", obj{"last_assistant_message": "Ship it?"}, "X-Tmux-Pane", "%9")
	f.st.Exec("UPDATE sessions SET live = 0 WHERE session_id = 's2'")
	f.sweep()
	eq(t, f.task("s2").State, "needs")
}
