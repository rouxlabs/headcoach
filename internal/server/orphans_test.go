package server

import (
	"net/url"
	"testing"
)

// A delete ends the sessions of the board's own tmux when asked, those of the tasks under it too, and never
// one in your tmux or in Herdr.
func TestDeleteCanEndTheSessionsOfTheBoardsTmux(t *testing.T) {
	f := newPrivate(t)
	boss := f.newTask(obj{"start": true}).str("id")
	kid := f.newTask(obj{"start": true, "parent": boss}).str("id")
	socket := f.cfg.TmuxSocket()
	f.tmux.known["%7"] = true
	yours := f.hook("UserPromptSubmit", "s9", obj{"prompt": "mine"}, "X-Tmux-Pane", "%7")
	f.ok(f.do("PATCH", "/api/tasks/"+yours, obj{"parent": boss}))

	out := f.ok(f.do("DELETE", "/api/tasks/"+boss+"?kill=1", nil))
	eq(t, out.data["ended"], []any{boss, kid})
	eq(t, f.tmux.killed, []string{"%0|" + socket, "%1|" + socket})
	eq(t, f.tmux.known["%7"], true)
	eq(t, f.session("s9").Live, true)
	eq(t, f.count("tasks"), 0)

	// Without it, the session stays, as before.
	other := f.newTask(obj{"start": true}).str("id")
	eq(t, f.ok(f.do("DELETE", "/api/tasks/"+other, nil)).data["ended"], []any{})
	eq(t, len(f.tmux.killed), 2)
}

func TestOrphansOfTheBoardsTmux(t *testing.T) {
	f := newPrivate(t)
	kept := f.newTask(obj{"start": true}).str("id")
	gone := f.newTask(obj{"start": true}).str("id")
	f.ok(f.do("DELETE", "/api/tasks/"+gone, nil))
	f.tmux.privateKnown["%5"] = true // a pane the board never knew
	f.tmux.known["%7"] = true        // your tmux is never looked at
	f.hook("UserPromptSubmit", "s9", obj{"prompt": "mine"}, "X-Tmux-Pane", "%7")
	f.st.Exec("DELETE FROM tasks WHERE id = 's9'")

	list := f.ok(f.get("/api/orphans")).data["orphans"].([]any)
	var panes []string
	for _, o := range list {
		panes = append(panes, o.(obj)["pane"].(string))
	}
	if len(panes) != 2 || !(panes[0] == "%1" && panes[1] == "%5" || panes[0] == "%5" && panes[1] == "%1") {
		t.Fatalf("orphans = %v", list)
	}

	// A session lists them, and ends none.
	for _, h := range [][]string{{"X-HC-Task", kept}, {"X-HC-Session", "s9"}, {"X-HC-Agent", "1"}} {
		f.ok(f.do("GET", "/api/orphans", nil, h...))
		f.wantError(f.do("DELETE", "/api/orphans", nil, h...), 403)
		f.wantError(f.do("DELETE", "/api/orphans?pane="+url.QueryEscape("%5"), nil, h...), 403)
	}
	eq(t, len(f.tmux.killed), 0)

	socket := f.cfg.TmuxSocket()
	f.ok(f.do("DELETE", "/api/orphans?pane="+url.QueryEscape("%5"), nil))
	eq(t, f.tmux.killed, []string{"%5|" + socket})
	f.wantError(f.do("DELETE", "/api/orphans?pane="+url.QueryEscape("%0"), nil), 404) // a task holds it
	out := f.ok(f.do("DELETE", "/api/orphans", nil))
	eq(t, len(out.data["ended"].([]any)), 1)
	eq(t, f.tmux.killed, []string{"%5|" + socket, "%1|" + socket})
	eq(t, f.task(kept).State, "running")
	eq(t, len(f.ok(f.get("/api/orphans")).data["orphans"].([]any)), 0)

	// Without a tmux of its own, the board has no orphans.
	f.cfg.PrivateTmux = false
	eq(t, len(f.ok(f.get("/api/orphans")).data["orphans"].([]any)), 0)
}
