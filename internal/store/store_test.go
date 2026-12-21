package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The database holds every prompt and message: only you read it, and so its journal.
func TestTheDatabaseIsYoursOnly(t *testing.T) {
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "board.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(Task{ID: "task0001", Title: "x"}, "you"); err != nil {
		t.Fatal(err)
	}
	if mode(dir) != 0o700 || mode(path) != 0o600 || mode(path+"-wal") != 0o600 {
		t.Errorf("modes %v %v %v", mode(dir), mode(path), mode(path+"-wal"))
	}
	st.Close()
	// One an older hc left open to everyone is closed when the board opens it.
	for _, file := range []string{path, path + "-wal", path + "-shm"} {
		os.Chmod(file, 0o644)
	}
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, file := range []string{path, path + "-wal", path + "-shm"} {
		if mode(file) != 0o600 {
			t.Errorf("%s: %v", filepath.Base(file), mode(file))
		}
	}
}

func TestOpenFillsTheScheduleOfLastRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := st.CreateSchedule(Schedule{ID: "sched0001", Title: "Standup", Prompt: "summarise", At: "08:00"})
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []Task{{ID: "last0001", Title: "last", Source: "schedule"}, {ID: "old00001", Title: "old", Source: "schedule"},
		{ID: "hand0001", Title: "by hand"}} {
		if _, err := st.CreateTask(task, "you"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpdateSchedule(sc.ID, Fields{"last_task": "last0001"}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for id, want := range map[string]string{"last0001": "sched0001", "old00001": "", "hand0001": ""} {
		if task, err := st.Task(id); err != nil || task.Schedule != want {
			t.Errorf("task %s has the schedule %q, want %q (%v)", id, task.Schedule, want, err)
		}
	}
}

func TestOpenHidesTheTasksDoneBeforeTheHiddenColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []Task{{ID: "done0001", Title: "done", State: "done"}, {ID: "open0001", Title: "open", State: "running"}} {
		if _, err := st.CreateTask(task, "you"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Exec("ALTER TABLE tasks DROP COLUMN hidden"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// The board hid a done task on its own before: it stays hidden.
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"done0001": true, "open0001": false} {
		if task, err := st.Task(id); err != nil || task.Hidden != want {
			t.Errorf("task %s hidden %v, want %v (%v)", id, task.Hidden, want, err)
		}
	}
	if err := st.HideTask("done0001", false); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// Only once: a task shown again stays in sight at the next open.
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if task, _ := st.Task("done0001"); task.Hidden {
		t.Error("a task shown again is hidden at the next open")
	}
}

// A task keeps its newest messages only, and loses them all when it is deleted.
func TestMessagesAreTrimmedAndDeleted(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateTask(Task{ID: "t1", Title: "t"}, "you"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < messagesKept+2; i++ {
		if err := st.AddMessage(Message{TaskID: "t1", Sender: "task", SenderTask: "t2", Kind: "message", Text: "hi"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddMessage(Message{TaskID: "t3", Sender: "you", Kind: "message", Text: "other"}); err != nil {
		t.Fatal(err)
	}
	kept, err := st.Messages("t1")
	if err != nil || len(kept) != messagesKept || kept[0].ID != 3 || kept[0].SenderTask != "t2" || kept[0].At == 0 {
		t.Fatalf("kept %d, first %+v, %v", len(kept), kept[0], err)
	}
	if err := st.DeleteTask("t1"); err != nil {
		t.Fatal(err)
	}
	if kept, _ = st.Messages("t1"); len(kept) != 0 {
		t.Errorf("a deleted task keeps %d messages", len(kept))
	}
	if other, _ := st.Messages("t3"); len(other) != 1 {
		t.Errorf("another task lost its messages: %v", other)
	}
}

// A child's stop reaches its parent's inbox, one item per child; a move the parent made does not.
func TestInboxItems(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, task := range []Task{{ID: "boss", Title: "boss"}, {ID: "kid", Title: "kid", Parent: "boss", State: "running"}, {ID: "solo", Title: "solo"}} {
		if _, err := st.CreateTask(task, "you"); err != nil {
			t.Fatal(err)
		}
	}
	pending := func() []string {
		items, err := st.Inbox("WHERE delivered_at = 0 ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range items {
			out = append(out, it.ParentID+" "+it.ChildID+" "+it.State+" "+it.AskKind+" "+it.Ask+" "+it.Last)
		}
		return out
	}
	st.SetState("solo", "done", "hook", nil)
	st.SetState("kid", "needs", "hook", Fields{"ask": "A or B?", "ask_kind": "question"})
	if got := pending(); len(got) != 1 || got[0] != "boss kid needs question A or B? " {
		t.Fatalf("pending = %q", got)
	}
	st.SetState("kid", "running", "hook", nil)
	st.SetState("kid", "review", "hook", Fields{"last": "Pushed"})
	if got := pending(); len(got) != 1 || got[0] != "boss kid review   Pushed" {
		t.Fatalf("pending = %q", got)
	}
	st.SetState("kid", "done", ByTask("boss"), nil)
	if got := pending(); len(got) != 1 || got[0] != "boss kid review   Pushed" {
		t.Fatalf("a move by the parent itself: %q", got)
	}
	if TaskOf(ByTask("boss")) != "boss" || TaskOf("you") != "" {
		t.Error("TaskOf does not undo ByTask")
	}
	if err := st.DeleteTask("kid"); err != nil {
		t.Fatal(err)
	}
	if got := pending(); len(got) != 0 {
		t.Errorf("a deleted child leaves %q", got)
	}
}

func TestPinTask(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"first001", "second01"} {
		if _, err := st.CreateTask(Task{ID: id, Title: id}, "you"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Exec("UPDATE tasks SET updated_at = 1 WHERE id = ?", id); err != nil {
			t.Fatal(err)
		}
	}
	pinned := func(id string) float64 {
		t.Helper()
		task, err := st.Task(id)
		if err != nil || task == nil {
			t.Fatalf("task %s: %v", id, err)
		}
		if task.UpdatedAt != 1 {
			t.Errorf("pinning %s counted as activity: updated_at %v", id, task.UpdatedAt)
		}
		return task.PinnedAt
	}
	if pinned("first001") != 0 {
		t.Error("a new task is pinned")
	}
	for _, id := range []string{"first001", "second01"} {
		if err := st.PinTask(id, true); err != nil {
			t.Fatal(err)
		}
	}
	first, second := pinned("first001"), pinned("second01")
	if first == 0 || second < first {
		t.Errorf("pinned at %v then %v", first, second)
	}
	// Pinned again, the first keeps its place above the second.
	if err := st.PinTask("first001", true); err != nil {
		t.Fatal(err)
	}
	if again := pinned("first001"); again != first {
		t.Errorf("pinned again, the first moved from %v to %v", first, again)
	}
	if err := st.PinTask("first001", false); err != nil {
		t.Fatal(err)
	}
	if pinned("first001") != 0 || pinned("second01") != second {
		t.Error("unpinning the first changed the pins")
	}
}

func TestHideDone(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"old00001", "recent01", "pinned01", "shown001", "running1"} {
		if _, err := st.CreateTask(Task{ID: id, Title: id, State: "done"}, "hook"); err != nil {
			t.Fatal(err)
		}
	}
	st.Exec("UPDATE history SET at = 100 WHERE task_id != 'recent01'")
	st.PinTask("pinned01", true)
	st.HideTask("shown001", false) // shown again by you, after it went to Done
	st.SetState("running1", "running", "hook", nil)
	n, err := st.HideDone(1000)
	if err != nil || n != 1 {
		t.Errorf("hid %d: %v", n, err)
	}
	for id, want := range map[string]bool{"old00001": true, "recent01": false, "pinned01": false, "shown001": false, "running1": false} {
		if task, _ := st.Task(id); task.Hidden != want {
			t.Errorf("%s hidden = %v", id, task.Hidden)
		}
	}
	// Back in Done, it hides again once it has been there long enough.
	st.SetState("shown001", "running", "hook", nil)
	st.SetState("shown001", "done", "hook", nil)
	st.HideDone(Now() + 1)
	if task, _ := st.Task("shown001"); !task.Hidden {
		t.Error("a task done again stays in sight")
	}
}

func TestSeeTask(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateTask(Task{ID: "seen0001", Title: "seen"}, "you"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Exec("UPDATE tasks SET updated_at = 1 WHERE id = 'seen0001'"); err != nil {
		t.Fatal(err)
	}
	if task, _ := st.Task("seen0001"); task.SeenAt != 0 {
		t.Errorf("a new task was seen at %v", task.SeenAt)
	}
	before := Now()
	if err := st.SeeTask("seen0001"); err != nil {
		t.Fatal(err)
	}
	task, err := st.Task("seen0001")
	if err != nil {
		t.Fatal(err)
	}
	if task.SeenAt < before {
		t.Errorf("seen at %v, before %v", task.SeenAt, before)
	}
	if task.UpdatedAt != 1 {
		t.Errorf("seeing a task counted as activity: updated_at %v", task.UpdatedAt)
	}
}

func TestQuestionsGoWithTheirAsk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(Task{ID: "ask00001", Title: "ask"}, "you"); err != nil {
		t.Fatal(err)
	}
	// A board from before the column gets it.
	if _, err := st.Exec("ALTER TABLE tasks DROP COLUMN questions"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	asked := `[{"question":"Which?","header":"H","options":[{"label":"A","description":"a"}],"multi_select":true}]`
	questions := func() string {
		task, err := st.Task("ask00001")
		if err != nil {
			t.Fatal(err)
		}
		return task.Questions
	}
	set := func(state string, fields Fields) {
		if _, err := st.SetState("ask00001", state, "hook", fields); err != nil {
			t.Fatal(err)
		}
	}
	set("needs", Fields{"ask": "Which?", "ask_kind": "dialog", "questions": asked})
	task, _ := st.Task("ask00001")
	if got := task.Asked(); len(got) != 1 || got[0].Options[0].Description != "a" || !got[0].MultiSelect {
		t.Errorf("asked %+v", got)
	}
	// Staying in needs without a new ask keeps them; a new ask, or a move, drops them.
	set("needs", Fields{"last": "still"})
	if questions() != asked {
		t.Error("the questions went without their ask")
	}
	set("needs", Fields{"ask": "Claude needs your permission", "ask_kind": "permission"})
	if questions() != "" {
		t.Error("a new ask kept the questions of the old one")
	}
	set("needs", Fields{"ask": "Which?", "ask_kind": "dialog", "questions": asked})
	set("running", nil)
	if questions() != "" {
		t.Error("a move kept the questions")
	}
	if task, _ := st.Task("ask00001"); task.Asked() != nil {
		t.Error("no questions parse to some")
	}
}

func TestMasterMark(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"first001", "second01", "cleared1"} {
		if _, err := st.CreateTask(Task{ID: id, Title: id}, "you"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Exec("UPDATE tasks SET updated_at = 1 WHERE id = ?", id); err != nil {
			t.Fatal(err)
		}
	}
	master := func() string {
		t.Helper()
		task, err := st.Master()
		if err != nil {
			t.Fatal(err)
		}
		if task == nil {
			return ""
		}
		if task.UpdatedAt != 1 {
			t.Errorf("the mark counted as activity: updated_at %v", task.UpdatedAt)
		}
		return task.ID
	}
	eq(t, master(), "")
	if err := st.SetMaster("first001"); err != nil {
		t.Fatal(err)
	}
	eq(t, master(), "first001")
	since, _ := st.Task("first001")
	// Set again, it keeps when it became the master.
	if err := st.SetMaster("first001"); err != nil {
		t.Fatal(err)
	}
	again, _ := st.Task("first001")
	eq(t, again.MasterAt, since.MasterAt)
	// One task at a time carries it.
	if err := st.SetMaster("second01"); err != nil {
		t.Fatal(err)
	}
	eq(t, master(), "second01")
	var marked int
	st.QueryRow("SELECT count(*) FROM tasks WHERE master_at > 0").Scan(&marked)
	eq(t, marked, 1)
	// Moved on, it keeps its time; a task without the mark has none to give.
	before, _ := st.Task("second01")
	if err := st.MoveMaster("second01", "cleared1"); err != nil {
		t.Fatal(err)
	}
	eq(t, master(), "cleared1")
	moved, _ := st.Task("cleared1")
	eq(t, moved.MasterAt, before.MasterAt)
	if err := st.MoveMaster("first001", "second01"); err != nil {
		t.Fatal(err)
	}
	eq(t, master(), "cleared1")
	if err := st.ClearMaster(); err != nil {
		t.Fatal(err)
	}
	eq(t, master(), "")
}

func eq(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// A task keeps what drives it as it was set; a board from before the columns gets them, empty.
func TestKindAndRef(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hc.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(Task{ID: "old00001", Title: "old"}, "you"); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"kind", "ref"} {
		if _, err := st.Exec("ALTER TABLE tasks DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if old, err := st.Task("old00001"); err != nil || old.Kind != "" || old.Ref != "" {
		t.Fatalf("old task = %+v, %v", old, err)
	}
	if _, err := st.CreateTask(Task{ID: "new00001", Title: "new", Kind: "todo", Ref: "https://example.com/todo/1"}, "you"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateTask("old00001", Fields{"kind": "guide", "ref": "https://example.com/q"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][2]string{"new00001": {"todo", "https://example.com/todo/1"}, "old00001": {"guide", "https://example.com/q"}} {
		if task, _ := st.Task(id); task.Kind != want[0] || task.Ref != want[1] {
			t.Errorf("%s = %q %q, want %v", id, task.Kind, task.Ref, want)
		}
	}
	if err := st.UpdateTask("new00001", Fields{"parent": "old00001"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"old00001": true, "new00001": false} {
		if got, err := st.HasChildren(id); err != nil || got != want {
			t.Errorf("HasChildren(%s) = %v, %v", id, got, err)
		}
	}
}

// The kind shown is the one set, else derived: lead, mr, then untracked in a tracked profile.
func TestShownKind(t *testing.T) {
	for _, c := range []struct {
		task            Task
		drives, tracked bool
		want            string
	}{
		{Task{}, false, false, ""},
		{Task{}, false, true, Untracked},
		{Task{Kind: "guide"}, true, true, "guide"},
		{Task{}, true, true, "lead"},
		{Task{Ref: "https://gitlab.example.com/group/repo/-/merge_requests/12"}, false, true, "mr"},
		{Task{Ref: "https://github.com/acme/repo/pull/7"}, false, false, "mr"},
		{Task{Ref: "https://example.com/todo/3"}, false, true, Untracked},
		{Task{Ref: "https://example.com/todo/3", Kind: "todo"}, false, true, "todo"},
		{Task{Ref: "https://github.com/acme/repo/pull/7"}, true, false, "lead"},
	} {
		if got := ShownKind(&c.task, c.drives, c.tracked); got != c.want {
			t.Errorf("ShownKind(%+v, %v, %v) = %q, want %q", c.task, c.drives, c.tracked, got, c.want)
		}
	}
}
