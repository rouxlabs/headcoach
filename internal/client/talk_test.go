package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/config"
)

// A stream that drops is opened again after the last event seen, with nothing missed or repeated.
func TestEventsResumeAfterADrop(t *testing.T) {
	retryEvery = 10 * time.Millisecond
	var mu sync.Mutex
	var asked []string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Query().Get("cursor")+"|"+r.Header.Get("Last-Event-ID"))
		n := len(asked)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			fmt.Fprint(w, ": ping\n\nid: b.1\nevent: say\ndata: {\"text\":\"One.\",\"turn_end\":false,\"at\":1}\n\n")
			// and the connection drops
		default:
			fmt.Fprint(w, "id: b.2\nevent: state\ndata: {\"state\":\"done\",\"ask\":\"\"}\n\n")
			fmt.Fprint(w, "id: b.3\nevent: say\ndata: {\"text\":\"\",\n")
			fmt.Fprint(w, "data: \"turn_end\":true,\"at\":2}\n\n")
		}
	}))
	defer daemon.Close()
	var got []string
	err := New(daemon.URL).Events(context.Background(), "b.0", func(ev Event) bool {
		got = append(got, ev.ID+" "+ev.Name+" "+string(ev.Data))
		return ev.ID != "b.3"
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`b.1 say {"text":"One.","turn_end":false,"at":1}`,
		`b.2 state {"state":"done","ask":""}`,
		"b.3 say {\"text\":\"\",\n\"turn_end\":true,\"at\":2}",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events:\n%s", strings.Join(got, "\n"))
	}
	if strings.Join(asked, " ") != "b.0| b.0|b.1" {
		t.Errorf("asked %q", asked)
	}
}

// A refused stream is an error at once; a stream that ends with the context gives the context's error.
func TestEventsRefusedOrTimedOut(t *testing.T) {
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error": "'x' is not a cursor this daemon gave"}`)
	}))
	defer refused.Close()
	err := New(refused.URL).Events(context.Background(), "x", func(Event) bool { return true })
	if err == nil || err.Error() != "'x' is not a cursor this daemon gave" {
		t.Errorf("refused: %v", err)
	}
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer quiet.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := New(quiet.URL).Events(ctx, "", func(Event) bool { return true }); err != context.DeadlineExceeded {
		t.Errorf("timed out: %v", err)
	}
}

// The stream carries what every other request carries, so the daemon knows who listens: what a
// call to the daemon gains, the stream gains too.
func TestEventsCarryTheHeadersOfACall(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	t.Setenv("HC_TASK", "t1")
	t.Setenv("HC_STATE_DIR", t.TempDir())
	token, err := config.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := map[string]http.Header{}
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		if r.URL.Path == "/api/talk/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "id: b.1\nevent: say\ndata: {}\n\n")
			return
		}
		fmt.Fprint(w, "{}")
	}))
	defer daemon.Close()
	c := New(daemon.URL)
	if err := c.Call("GET", "/api/meta", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Events(context.Background(), "", func(Event) bool { return false }); err != nil {
		t.Fatal(err)
	}
	call, stream := seen["/api/meta"], seen["/api/talk/events"]
	for name := range call {
		if name != "Accept-Encoding" && name != "User-Agent" && stream.Get(name) != call.Get(name) {
			t.Errorf("the stream sent %s: %q, a call %q", name, stream.Get(name), call.Get(name))
		}
	}
	if stream.Get("Authorization") != "Bearer "+token || stream.Get("X-HC-Agent") != "1" || stream.Get("X-HC-Session") != "s1" || stream.Get("X-HC-Task") != "t1" {
		t.Errorf("stream headers: %v", stream)
	}
}

// What the master says reaches your terminal without the control characters it may carry.
func TestEventsDecodePlain(t *testing.T) {
	var said Say
	ev := Event{Name: "say", Data: []byte(`{"text":"\u001b]52;c;aGk=\u0007Done.\n\u001b[2Jok","turn_end":true}`)}
	if err := ev.Decode(&said); err != nil {
		t.Fatal(err)
	}
	if said.Text != "]52;c;aGk=Done.\n[2Jok" || !said.TurnEnd {
		t.Errorf("said = %+v", said)
	}
}
