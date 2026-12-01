package board

import (
	"testing"

	"github.com/rouxlabs/headcoach/internal/store"
)

func (f *fixture) retitle(id, ai, custom string) string {
	f.t.Helper()
	if _, err := f.b.Retitle(id, ai, custom); err != nil {
		f.t.Fatal(err)
	}
	return f.task(id).Title
}

func TestRetitleOrder(t *testing.T) {
	f := newFixture(t)
	f.on("UserPromptSubmit", P{"prompt": "look at the flaky login test please"})
	f.st.Exec("UPDATE tasks SET updated_at = 1 WHERE id = 's1'")
	eq(t, f.retitle("s1", "", ""), "look at the flaky login test please")
	// The model's name for the session, then a newer one.
	eq(t, f.retitle("s1", "Flaky login test", ""), "Flaky login test")
	eq(t, f.retitle("s1", "Fix flaky login test", ""), "Fix flaky login test")
	// A /rename wins over the model, and stays when the model writes again.
	eq(t, f.retitle("s1", "", "login"), "login")
	eq(t, f.retitle("s1", "Something else", ""), "login")
	task := f.task("s1")
	eq(t, []any{task.Prompt, task.UpdatedAt}, []any{"look at the flaky login test please", 1.0})
	// A title set in hc wins over both.
	f.st.UpdateTask("s1", store.Fields{"title": "Mine", "titled": 1})
	eq(t, f.retitle("s1", "Again", "again"), "Mine")
}

// The task a /clear opens stays blank, out of the boards, until its first prompt names it.
func TestRetitleLeavesABlankTaskBlank(t *testing.T) {
	f := newFixture(t)
	pane := Origin{Pane: "%1"}
	f.from("s1", pane, "UserPromptSubmit", P{"prompt": "first"})
	f.from("s2", pane, "SessionStart", P{"source": "clear"})
	f.retitle("s2", "Early name", "")
	eq(t, Blank(f.task("s2")), true)
	f.from("s2", pane, "UserPromptSubmit", P{"prompt": "second"})
	eq(t, f.retitle("s2", "", ""), "Early name")
}

// A task from before titles came from Claude Code keeps a title it was given in hc.
func TestRetitleTellsTheTitlesOfOlderTasks(t *testing.T) {
	f := newFixture(t)
	for id, task := range map[string]store.Task{
		"prompted": {Title: "fix it", Prompt: "fix it\nwith care", Source: "session"},
		"long":     {Title: TitleFromPrompt("a very long first line that the board clipped at seventy two runes, for sure"), Prompt: "a very long first line that the board clipped at seventy two runes, for sure", Source: "session"},
		"labeled":  {Title: "check the docs", Prompt: "[from task 1a2b3c4d] check the docs", Source: "manual"},
		"renamed":  {Title: "My name", Prompt: "fix it", Source: "session"},
		"run":      {Title: "Standup · Mon Nov 30", Prompt: "Standup · Mon Nov 30", Source: "schedule"},
	} {
		task.ID = id
		f.st.CreateTask(task, "hook")
		f.st.Exec("UPDATE tasks SET titled = -1 WHERE id = ?", id)
	}
	for id, want := range map[string]string{"prompted": "Named", "long": "Named", "labeled": "Named", "renamed": "My name",
		"run": "Standup · Mon Nov 30"} {
		eq(t, []string{id, f.retitle(id, "Named", "")}, []string{id, want})
	}
}
