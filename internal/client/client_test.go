package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/api"
	"github.com/rouxlabs/headcoach/internal/config"
)

// A daemon too slow to answer is told apart from one that is not there: the slow one may have done
// what was asked.
func TestNoAnswerIsNotNoDaemon(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer slow.Close()
	err := New(slow.URL).CallFor(50*time.Millisecond, "POST", "/api/tasks", map[string]string{"title": "x"}, nil)
	var late NoAnswer
	if !errors.As(err, &late) || !strings.Contains(err.Error(), "did not answer within 50ms") {
		t.Fatalf("a slow daemon: %v", err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := "http://" + l.Addr().String()
	l.Close()
	err = New(gone).CallFor(time.Second, "GET", "/api/tasks", nil, nil)
	if errors.As(err, &late) || !strings.HasPrefix(err.Error(), "No daemon at "+gone) {
		t.Fatalf("no daemon: %v", err)
	}
}

// A command an agent runs tells the daemon which session it runs in; one you type outside a session
// sends nothing, and counts as yours.
func TestCallerHeaders(t *testing.T) {
	var got http.Header
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header }))
	defer daemon.Close()
	t.Setenv("CLAUDECODE", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("HC_TASK", "")
	if err := New(daemon.URL).Call("GET", "/api/tasks", nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"X-HC-Session", "X-HC-Task", "X-HC-Agent"} {
		if got.Get(name) != "" {
			t.Errorf("outside a session, %s = %q", name, got.Get(name))
		}
	}
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	t.Setenv("HC_TASK", "t1")
	if err := New(daemon.URL).Call("POST", "/api/tasks/t2/reply", map[string]string{"text": "x"}, nil); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-HC-Session") != "s1" || got.Get("X-HC-Task") != "t1" || got.Get("X-HC-Agent") != "1" {
		t.Errorf("inside a session: %v", got)
	}
}

// hc proves it is you with the token the daemon wrote, read again on each request.
func TestTheTokenGoesWithEachRequest(t *testing.T) {
	var got string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		if got == "" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error": "no token"}`))
		}
	}))
	defer daemon.Close()
	t.Setenv("HC_STATE_DIR", t.TempDir())
	err := New(daemon.URL).Call("GET", "/api/tasks", nil, nil)
	if refused := (Refused{}); !errors.As(err, &refused) || refused.Status != 401 || err.Error() != "no token" {
		t.Errorf("without a token file: %v", err)
	}
	token, err := config.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := New(daemon.URL).Call("GET", "/api/tasks", nil, nil); err != nil || got != "Bearer "+token {
		t.Errorf("sent %q, %v", got, err)
	}
}

// A daemon from before pins answers with the task as it was: the pin did not happen, and says so.
func TestPinAgainstAnOlderDaemon(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"id": "task0001", "short": "task0001"})
	}))
	defer old.Close()
	if _, err := New(old.URL).Pin("task0001", true); err == nil || !strings.Contains(err.Error(), "hc restart") {
		t.Errorf("pin against an older daemon: %v", err)
	}
	if _, err := New(old.URL).Pin("task0001", false); err != nil {
		t.Errorf("unpin against an older daemon: %v", err)
	}
}

// Entering a task notes it as seen, for the switcher of recent tasks; a daemon that refuses it does not
// keep you out.
func TestEnterSeesTheTask(t *testing.T) {
	var calls []string
	status := http.StatusOK
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, fmt.Sprintf("%s %s %v", r.Method, r.URL.Path, body))
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"id": "task0001"})
	}))
	defer daemon.Close()
	live := api.Task{Live: true, Attach: []string{"tmux", "attach"}}
	live.ID = "task0001"
	for _, code := range []int{http.StatusOK, http.StatusInternalServerError} {
		calls, status = nil, code
		attach, err := New(daemon.URL).Enter(live)
		if err != nil || len(attach) != 2 {
			t.Errorf("enter with the daemon answering %d: %v, %v", code, attach, err)
		}
		if want := []string{"PATCH /api/tasks/task0001 map[seen:true]"}; !slices.Equal(calls, want) {
			t.Errorf("calls %q, want %q", calls, want)
		}
	}
}

// The token goes to this computer's daemon only, never to one HC_URL names elsewhere.
func TestTheTokenStaysOnThisComputer(t *testing.T) {
	for host, want := range map[string]bool{"127.0.0.1": true, "::1": true, "localhost": true, "127.0.0.2": true,
		"board.example.ts.net": false, "100.64.0.1": false, "192.168.1.2": false, "": false} {
		if got := loopback(host); got != want {
			t.Errorf("loopback(%q) = %v", host, got)
		}
	}
}

// What the daemon answers reaches a terminal: no string of it carries a control character but newlines
// and tabs, whatever its place in the answer.
func TestAnswersReachTheTerminalWithoutControlCharacters(t *testing.T) {
	const dirty = "a\x1b]52;c;aGk=\x07\x1b[2K\u009bb\r\n\tc"
	const clean = "a]52;c;aGk=[2Kb\n\tc"
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refused" {
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{"error": dirty})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": dirty, "title": dirty, "last": dirty, "nested": map[string]any{"list": []any{dirty, 1, map[string]any{"k": dirty}}},
		})
	}))
	defer daemon.Close()
	c := New(daemon.URL)

	var task api.Task
	if err := c.Call("GET", "/task", nil, &task); err != nil {
		t.Fatal(err)
	}
	if task.ID != clean || task.Title != clean || task.Last != clean {
		t.Errorf("task %q %q %q", task.ID, task.Title, task.Last)
	}
	var loose map[string]any
	if err := c.Call("GET", "/task", nil, &loose); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(loose)
	if strings.Contains(string(raw), `\u001b`) || strings.Contains(string(raw), `\u0007`) || strings.Contains(string(raw), "\u009b") ||
		strings.Count(string(raw), `a]52;c;aGk=[2Kb\n\tc`) != 5 {
		t.Errorf("answer %s", raw)
	}
	if err := c.Call("GET", "/refused", nil, nil); err == nil || err.Error() != clean {
		t.Errorf("refused: %q", err)
	}
}
