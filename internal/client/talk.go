package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

// Event is one event of the stream of what the master says: a say or a state, its data as the
// daemon wrote it, and the cursor that resumes after it.
type Event struct {
	Name string          `json:"event"`
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

// Decode reads an event's data into out, without the control characters an agent's words may carry,
// as every other answer of the daemon.
func (e Event) Decode(out any) error {
	if err := json.Unmarshal(e.Data, out); err != nil {
		return err
	}
	plain(reflect.ValueOf(out))
	return nil
}

// Say is the data of a say event: a text block of the master, to read aloud.
type Say struct {
	Text    string `json:"text"`
	TurnEnd bool   `json:"turn_end"`
	At      int64  `json:"at"`
}

// Heard is the data of a heard event: the master was given what you said, and its answer follows.
type Heard struct {
	Talk string `json:"talk"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// State is the data of a state event: the master's new state, and what it asks in needs.
type State struct {
	State string `json:"state"`
	Ask   string `json:"ask"`
}

// Talked is the answer of POST /api/talk: the master's task, the talk id its heard event names, and
// the cursor to follow what it says back from.
type Talked struct {
	Task   string `json:"task"`
	Talk   string `json:"talk"`
	Cursor string `json:"cursor"`
}

// Talk types what you said into the master's session.
func (c *Client) Talk(text string) (Talked, error) {
	var out Talked
	err := c.Call("POST", "/api/talk", map[string]string{"text": text}, &out)
	return out, err
}

// retryEvery is how long Events waits before it opens a dropped stream again.
var retryEvery = time.Second

// Events follows what the master says from a cursor, empty for from now on, and hands each event to
// visit until it returns false, then returns nil. A stream that drops is opened again after the last
// event seen, until ctx ends: then it returns ctx's error. A daemon that refuses the stream, or is not
// there when it starts, is an error at once.
func (c *Client) Events(ctx context.Context, cursor string, visit func(Event) bool) error {
	last, opened := "", false
	for {
		done, err := c.stream(ctx, cursor, &last, &opened, visit)
		if done {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, refused := err.(refusal); refused || !opened {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryEvery):
		}
	}
}

// refusal is an error the daemon answered with: asking again would get the same.
type refusal struct{ message string }

func (e refusal) Error() string { return e.message }

// stream reads one connection of the stream. done says visit asked to stop. last is the id of the
// last event seen, which a new connection resumes after; opened is set once a connection is.
func (c *Client) stream(ctx context.Context, cursor string, last *string, opened *bool, visit func(Event) bool) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.URL+"/api/talk/events?cursor="+url.QueryEscape(cursor), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if *last != "" {
		req.Header.Set("Last-Event-ID", *last)
	}
	c.identify(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("No daemon at %s. Start it with: hc service install, or hc serve", c.URL)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		var refused struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &refused) == nil && refused.Error != "" {
			return false, refusal{refused.Error}
		}
		return false, refusal{fmt.Sprintf("The daemon answered %d", resp.StatusCode)}
	}
	*opened = true
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 64<<10), 16<<20)
	var ev Event
	var data []string
	for lines.Scan() {
		line := lines.Text()
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case line == "":
			if ev.Name != "" && len(data) > 0 {
				ev.Data = json.RawMessage(strings.Join(data, "\n"))
				if ev.ID != "" {
					*last = ev.ID
				}
				if !visit(ev) {
					return true, nil
				}
			}
			ev, data = Event{}, nil
		case field == "": // a comment, such as the ping
		case field == "id":
			ev.ID = value
		case field == "event":
			ev.Name = value
		case field == "data":
			data = append(data, value)
		}
	}
	return false, lines.Err()
}
