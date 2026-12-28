package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/transcript"
)

// You talk to the master by voice: POST /api/talk types what you said into its session, and
// GET /api/talk/events streams back what it writes, a sentence block at a time, and its state.
//
// The daemon follows the master's transcript as it grows. It holds the latest text block until it
// knows whether the turn goes on, so the last words of a turn carry turn_end. Each message you say has
// a talk id, and a heard event says when the master was given it: what comes after is its answer.
// The events live in memory: a cursor names one of them, and a daemon that restarted starts a new run.
const (
	talkEvery     = 400 * time.Millisecond // how often the daemon looks at the master's transcript
	talkKept      = 1000                   // how many events a client can resume from
	talkReadLimit = 64 << 20               // the most of a transcript one look reads
	talkEndWait   = 2 * time.Second        // how long a turn's end waits for the transcript to have its last words
	talkHeardFor  = time.Hour              // how long a message waits to be given to the master
	talkDeliver   = 5 * time.Second        // how long a talk waits for the master to take the words
)

// talkStates are the states of the master a client hears of. Backlog, where a cleared session waits
// for its first prompt, says nothing new.
var talkStates = map[string]bool{"running": true, "needs": true, "review": true, "done": true, "parked": true}

// say is the data of a say event: a text block of the master, read aloud.
type say struct {
	Text    string `json:"text"`
	TurnEnd bool   `json:"turn_end"`
	At      int64  `json:"at"`
}

// talkHeard is the data of a heard event: the master was given what you said, its answer comes next.
type talkHeard struct {
	Talk string `json:"talk"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// spoken is a message you said, until the master is given it.
type spoken struct {
	talk, text string
	at         time.Time
}

// talkState is the data of a state event.
type talkState struct {
	State string `json:"state"`
	Ask   string `json:"ask"`
}

type talkEvent struct {
	seq  int64
	name string // say, heard or state
	data []byte // its JSON
}

// talkHub keeps the events and follows the master's transcript. Its lock is taken after the server's,
// never before.
type talkHub struct {
	mu     sync.Mutex
	boot   string
	seq    int64
	events []talkEvent     // the last talkKept, oldest first
	wake   chan struct{}   // closed, then replaced, on each new event
	quit   chan struct{}   // closed when the daemon shuts down
	once   sync.Once       // closes quit
	since  float64         // when the daemon started: a session older than that is read from where it stands
	wait   time.Duration   // how long a turn's end waits for the transcript, talkEndWait but in tests
	within time.Duration   // how long a talk waits to be taken, talkDeliver but in tests
	taken  map[string]bool // the talks waiting to be taken, true once the master took them
	master string          // the task the reader follows
	path   string          // the transcript it reads
	offset int64           // where it reads next, the start of a line
	held   *string         // the latest text block, until it is known whether the turn goes on
	said   string          // the last text block said, as written
	ended  bool            // a turn ended on the Stop hook's words: its text in the transcript is skipped
	ending *string         // the last words of a turn that ended before the transcript had them
	endsAt time.Time       // when that turn ended
	sent   []spoken        // what you said that the master was not given yet, oldest first
	given  []string        // prompts heard from the hook, squeezed, that the transcript has yet to show
	open   bool            // the turn wrote text or ran a tool, and its turn_end did not go out yet
	busy   bool            // a turn runs: it was given a prompt, and its Stop hook did not come yet
	over   *string         // the last words of a turn the next prompt closed before its Stop hook came
	state  talkState       // the master's state last said
}

func newTalkHub() *talkHub {
	return &talkHub{boot: strconv.FormatInt(time.Now().UnixNano(), 36), wake: make(chan struct{}),
		quit: make(chan struct{}), since: store.Now(), wait: talkEndWait, within: talkDeliver, taken: map[string]bool{}}
}

// cursor names an event.
func (h *talkHub) cursor(seq int64) string { return h.boot + "." + strconv.FormatInt(seq, 10) }

// after reads a cursor: the events to send come after the number it returns. No cursor means from
// now on; one from before the daemon restarted means every event since.
func (h *talkHub) after(cursor string) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cursor == "" {
		return h.seq, nil
	}
	boot, n, found := strings.Cut(cursor, ".")
	seq, err := strconv.ParseInt(n, 10, 64)
	if !found || err != nil || seq < 0 || boot == "" {
		return 0, fail(400, "'%s' is not a cursor this daemon gave", cursor)
	}
	if boot != h.boot || seq > h.seq {
		return 0, nil
	}
	return seq, nil
}

// next returns the events after seq, and what closes when another one comes.
func (h *talkHub) next(seq int64) ([]talkEvent, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []talkEvent
	for _, ev := range h.events {
		if ev.seq > seq {
			out = append(out, ev)
		}
	}
	return out, h.wake
}

// publish adds an event and wakes the streams. The caller holds the lock.
func (h *talkHub) publish(name string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		log.Printf("talk: %v", err)
		return
	}
	h.seq++
	h.events = append(h.events, talkEvent{h.seq, name, raw})
	if len(h.events) > talkKept {
		h.events = h.events[len(h.events)-talkKept:]
	}
	close(h.wake)
	h.wake = make(chan struct{})
}

// say adds a say event for a text block, read aloud. A block with nothing to say is left out,
// unless it ends the turn. The caller holds the lock.
func (h *talkHub) say(written string, end bool) {
	text := transcript.Speakable(written)
	if text == "" && !end {
		return
	}
	if written != "" {
		h.said = written
	}
	if end {
		h.open = false
	}
	h.publish("say", say{Text: text, TurnEnd: end, At: time.Now().Unix()})
}

// release says the held text block, if any.
func (h *talkHub) release(end bool) {
	if h.held == nil {
		return
	}
	written := *h.held
	h.held = nil
	h.say(written, end)
}

// finish ends a turn whose last words the transcript did not show in time: they come from the Stop hook,
// and what the transcript shows of that turn later is skipped, until the next one.
func (h *talkHub) finish() {
	if h.ending == nil {
		return
	}
	last := *h.ending
	h.ending = nil
	h.release(false)
	h.say(last, true)
	h.ended = true
}

// drop forgets what the reader followed: the mark moved, and nothing of the old master is said.
func (h *talkHub) drop() {
	h.master, h.path, h.offset, h.held, h.ending, h.ended, h.sent, h.given, h.open = "", "", 0, nil, nil, false, nil, nil, false
	h.busy, h.over = false, nil
	h.state = talkState{}
}

// expect notes a message you said, and returns its talk id.
func (h *talkHub) expect(text string) string {
	talk := board.NewID()
	h.sent = append(h.sent, spoken{talk, text, time.Now()})
	return talk
}

// forget drops a message that never reached the master.
func (h *talkHub) forget(talk string) {
	h.sent = slices.DeleteFunc(h.sent, func(m spoken) bool { return m.talk == talk })
}

// hear says heard for each message you said that the master was given, oldest first: a prompt, or
// several queued messages Claude Code gave it at once.
func (h *talkHub) hear(given string) {
	if len(h.sent) == 0 {
		return
	}
	parts := voiceParts(given)
	var waiting []spoken
	for _, m := range h.sent {
		said := squeeze(board.VoiceLabel + m.text)
		if parts[said] == 0 {
			waiting = append(waiting, m)
			continue
		}
		parts[said]--
		h.took(m.talk)
		h.publish("heard", talkHeard{Talk: m.talk, Text: m.text, At: time.Now().Unix()})
	}
	h.sent = waiting
}

// queued notes the messages you said that Claude Code queued while the master works: it took them,
// and gives them to the master at its next step, when they are heard.
func (h *talkHub) queued(given string) {
	parts := voiceParts(given)
	for _, m := range h.sent {
		if took, waits := h.taken[m.talk]; !waits || took {
			continue // the same words said before were taken already
		}
		if said := squeeze(board.VoiceLabel + m.text); parts[said] > 0 {
			parts[said]--
			h.took(m.talk)
		}
	}
}

// took marks a talk as taken by the master, when a talk waits for it.
func (h *talkHub) took(talk string) {
	if _, waits := h.taken[talk]; waits {
		h.taken[talk] = true
	}
}

// voiceParts counts the messages you said in a text the master was given, squeezed. Each message is one
// line that starts with its label, so the text is cut at each label: "yes" is not in "yes please".
func voiceParts(given string) map[string]int {
	label := strings.TrimSpace(board.VoiceLabel)
	parts := map[string]int{}
	for _, line := range strings.Split(given, "\n") {
		line = squeeze(line)
		for {
			at := strings.LastIndex(line, label)
			if at < 0 {
				break
			}
			parts[strings.TrimSpace(line[at:])]++
			line = line[:at]
		}
	}
	return parts
}

// squeeze puts a text on one line, its whitespace squeezed, to compare two copies of it.
func squeeze(text string) string { return strings.Join(strings.Fields(text), " ") }

// ends tells whether a message ends with a text block: the Stop hook gives the whole last message,
// which may hold several blocks.
func ends(message, block string) bool {
	block = squeeze(block)
	return block != "" && strings.HasSuffix(squeeze(message), block)
}

// RunTalk follows the master's transcript until stop is closed.
func (s *Server) RunTalk(stop <-chan struct{}) {
	tick := time.NewTicker(talkEvery)
	defer tick.Stop()
	for {
		s.followMaster()
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// Shutdown ends the event streams, so the daemon can stop without waiting for them.
func (s *Server) Shutdown() {
	s.talk.once.Do(func() { close(s.talk.quit) })
}

// followMaster reads what the master wrote since the last look, and says its state.
func (s *Server) followMaster() {
	h := s.talk
	h.mu.Lock()
	defer h.mu.Unlock()
	if master := s.follow(); master != nil {
		s.sayState(master)
	}
}

// talkHook tells the talk stream about a hook event: the end of the master's turn, or a change of its
// state, at once rather than at the next look.
func (s *Server) talkHook(payload map[string]any, taskID string) {
	h := s.talk
	h.mu.Lock()
	defer h.mu.Unlock()
	name, _ := payload["hook_event_name"].(string)
	// A Stop or a session start may be the master's under another task: a /clear moves the mark.
	if taskID == "" || (taskID != h.master && name != "Stop" && name != "SessionStart") {
		return
	}
	master := s.follow()
	if master == nil {
		return
	}
	switch {
	case name == "Stop" && master.ID == taskID:
		last, _ := payload["last_assistant_message"].(string)
		h.endTurn(strings.TrimSpace(last))
	case name == "UserPromptSubmit" && master.ID == taskID:
		prompt, _ := payload["prompt"].(string)
		if h.busy {
			// Claude Code runs this hook as soon as it queues a prompt, before the master reads it: the
			// words are taken, and heard once the transcript shows the master was given them.
			h.queued(prompt)
			break
		}
		// Before the transcript has it: the turn before is over first, and what is left of it is said
		// before heard.
		h.busy = true
		h.finish()
		h.release(false)
		h.open = false
		h.hear(prompt)
		// The transcript shows the same prompt later: it is heard once.
		h.given = append(h.given, squeeze(prompt))
		if len(h.given) > 20 {
			h.given = h.given[1:]
		}
	}
	s.sayState(master)
}

// endTurn says the last words of a turn with turn_end. The Stop hook can come before the transcript
// has them: then the end waits for them, talkEndWait at most, see take and finish.
func (h *talkHub) endTurn(last string) {
	holds := func() bool { return h.held != nil && (last == "" || ends(last, *h.held)) }
	over := h.over
	h.over = nil
	if over != nil && !holds() && (last == "" || ends(last, *over)) {
		return // the Stop of a turn the next prompt closed already: the turn that runs goes on
	}
	h.busy = false
	h.finish()
	switch {
	case holds():
		h.release(true)
	case last == "" || h.held == nil && ends(last, h.said):
		h.say("", true)
	default:
		h.ending, h.endsAt = &last, time.Now()
	}
}

// sayState says the master's state when it changed. The caller holds the lock.
func (s *Server) sayState(master *store.Task) {
	if !talkStates[master.State] {
		return
	}
	now := talkState{State: master.State}
	if master.State == "needs" {
		now.Ask = master.Ask
	}
	if now != s.talk.state {
		s.talk.state = now
		s.talk.publish("state", now)
	}
}

// follow catches up with the master's transcript, and returns the master, nil when there is none.
// The caller holds the hub's lock.
func (s *Server) follow() *store.Task {
	h := s.talk
	master, err := s.st.Master()
	if err != nil {
		log.Printf("talk: %v", err)
		return nil
	}
	if master == nil {
		h.drop()
		return nil
	}
	if master.ID != h.master {
		// A new master, or the same session on a new task after a /clear: its state is said again.
		h.drop()
		h.master, h.busy = master.ID, master.State == "running"
	}
	latest, err := s.st.Sessions("WHERE task_id = ? AND transcript_path != '' ORDER BY started_at DESC, rowid DESC LIMIT 1", master.ID)
	if err != nil {
		log.Printf("talk: %v", err)
		return master
	}
	if len(latest) > 0 && latest[0].TranscriptPath != h.path {
		if h.path != "" {
			s.readTranscript() // what the old one wrote last, such as before a /clear
			h.release(true)
		}
		h.path, h.offset, h.ended = latest[0].TranscriptPath, 0, false
		// A session that started once the master was set is read from its start: a /clear opens one.
		if latest[0].StartedAt < max(h.since, master.MasterAt) {
			if info, err := os.Stat(h.path); err == nil {
				h.offset = info.Size()
			}
		}
	}
	s.readTranscript()
	if h.ending != nil && time.Since(h.endsAt) >= h.wait {
		h.finish()
	}
	h.sent = slices.DeleteFunc(h.sent, func(m spoken) bool { return time.Since(m.at) > talkHeardFor })
	return master
}

// readTranscript reads the whole lines the master's transcript gained since the last look. The caller
// holds the hub's lock.
func (s *Server) readTranscript() {
	h := s.talk
	if h.path == "" {
		return
	}
	fh, err := os.Open(h.path)
	if err != nil {
		return // not written yet
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if info.Size() < h.offset {
		h.offset = 0 // replaced by a shorter file
	}
	if info.Size() == h.offset {
		return
	}
	chunk := make([]byte, min(info.Size()-h.offset, talkReadLimit))
	n, err := fh.ReadAt(chunk, h.offset)
	if err != nil && !errors.Is(err, io.EOF) {
		log.Printf("talk: %v", err)
		return
	}
	chunk = chunk[:n]
	end := bytes.LastIndexByte(chunk, '\n')
	if end < 0 {
		if len(chunk) == talkReadLimit {
			h.offset += int64(len(chunk)) // one line longer than a look reads: a tool's output, skipped
		}
		return
	}
	h.offset += int64(end + 1)
	for _, line := range bytes.Split(chunk[:end], []byte("\n")) {
		for _, piece := range transcript.Pieces(line) {
			h.take(piece)
		}
	}
}

// take applies one piece of the transcript to what is said.
func (h *talkHub) take(piece transcript.Piece) {
	switch piece.Kind {
	case "text":
		if h.ended {
			return // the Stop hook said how its turn ended
		}
		h.release(false)
		h.held, h.open = &piece.Text, true
		// The last words of a turn that ended already.
		if h.ending != nil && strings.HasSuffix(squeeze(*h.ending), squeeze(piece.Text)) {
			h.ending = nil
			h.release(true)
		}
	case "tool":
		if !h.ended {
			h.release(false)
			h.open = true
		}
	case "user":
		if h.seen(piece.Text) {
			h.ended = false // the hook told of this prompt, and closed the turn before it
			return
		}
		late := h.busy && (h.held != nil || h.open) // its Stop hook may still come
		// A new turn, or an interrupt: a turn left without a Stop is over, with or without text.
		h.finish()
		if h.held != nil {
			h.release(true)
		} else if h.open {
			h.say("", true)
		}
		if late {
			said := h.said
			h.over = &said
		}
		h.ended, h.busy = false, true
		h.hear(piece.Text)
	case "enqueued":
		h.queued(piece.Text)
	case "queued":
		// Given while it works: its answer comes in the same turn.
		if !h.ended {
			h.release(false)
		}
		if !h.seen(piece.Text) {
			h.hear(piece.Text)
		}
	}
}

// seen tells whether the UserPromptSubmit hook gave this prompt already, and forgets it.
func (h *talkHub) seen(prompt string) bool {
	i := slices.Index(h.given, squeeze(prompt))
	if i >= 0 {
		h.given = slices.Delete(h.given, i, i+1)
	}
	return i >= 0
}

// talkBegin catches up with the master's transcript, notes a message you are about to say, and returns
// its talk id and the cursor of the last event: its heard and its answer come after it.
func (s *Server) talkBegin(text string) (talk, cursor string) {
	h := s.talk
	h.mu.Lock()
	defer h.mu.Unlock()
	if master := s.follow(); master != nil {
		s.sayState(master)
	}
	talk = h.expect(text)
	h.taken[talk] = false
	return talk, h.cursor(h.seq)
}

// talkForget drops a message that could not be typed, or that the master did not take.
func (s *Server) talkForget(talk string) {
	s.talk.mu.Lock()
	defer s.talk.mu.Unlock()
	s.talk.forget(talk)
	delete(s.talk.taken, talk)
}

// talkTaken waits until the master took a message you said: its prompt hook or its transcript shows
// it, or Claude Code queued it while the master works. False when it did not within talkDeliver: the
// keys went to something else on its screen, or nowhere. The caller holds no lock.
func (s *Server) talkTaken(talk string) bool {
	h := s.talk
	h.mu.Lock()
	until := time.Now().Add(h.within)
	h.mu.Unlock()
	for {
		s.followMaster()
		h.mu.Lock()
		took := h.taken[talk]
		if took || !time.Now().Before(until) {
			delete(h.taken, talk)
			h.mu.Unlock()
			return took
		}
		h.mu.Unlock()
		select {
		case <-h.quit:
		case <-time.After(talkEvery / 8):
		}
	}
}

// --- the API -------------------------------------------------------------------------

// postTalk types what you said into the master's session, and answers 202 with the cursor to follow
// its answer from once the master took it, within a second most of the time.
func (s *Server) postTalk(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	told, err := s.talkTo(r)
	s.mu.Unlock()
	if err == nil && !s.talkTaken(told.talk) {
		s.talkForget(told.talk)
		err = fail(504, "Not delivered: the master did not take your words within %s. Look at its screen", s.talk.within)
	}
	if err == nil {
		s.mu.Lock()
		err = s.talkRecord(told)
		s.mu.Unlock()
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"task": told.master.ID, "talk": told.talk, "cursor": told.cursor})
}

// told is a message typed into the master's session.
type told struct {
	master             *store.Task
	from               sender
	text, talk, cursor string
}

func (s *Server) talkTo(r *http.Request) (told, error) {
	data, err := body(r)
	if err != nil {
		return told{}, err
	}
	// One line: it is how the message is found again in the transcript.
	text := oneLine(str(data, "text"))
	if text == "" {
		return told{}, fail(400, "Nothing was said")
	}
	master, err := s.st.Master()
	if err != nil {
		return told{}, err
	}
	if master == nil {
		return told{}, errNoMaster
	}
	from, err := s.caller(r)
	if err != nil {
		return told{}, err
	}
	// [voice] says the words are yours: an agent's words never pass for them.
	if from.kind != board.FromYou {
		return told{}, fail(403, "Only you talk to the master by voice; from a session, send it a message with hc reply %s",
			board.Short(master.ID))
	}
	sess, err := s.reachable(master.ID)
	if err != nil {
		return told{}, err
	}
	if sess == nil {
		return told{}, fail(409, "The master has no live session: start it with hc start %s", board.Short(master.ID))
	}
	if s.showsDialog(master, sess) {
		return told{}, fail(409, "The master shows a dialog: answer it first")
	}
	// What covers its prompt, such as a panel, a menu or a dialog, would take the keys: the words would be lost.
	if sess.Pane != "" {
		typed, shown := promptBox(s.tmux.CaptureStyled(sess.Pane, sess.Socket))
		if !shown {
			return told{}, fail(409, "The master's prompt is not on its screen: close what covers it, a panel, a menu or a dialog, then talk again")
		}
		if typed != "" {
			return told{}, fail(409, "Words wait in the master's prompt: send or clear them, then talk again")
		}
	}
	talk, cursor := s.talkBegin(text)
	text = board.VoiceLabel + text
	// Claude Code queues a message that comes while it works, and reads it at its next step.
	if sess.Pane == "" {
		err = s.Herdr.Prompt(sess.HerdrPane, text, sess.HerdrSocket)
	} else {
		err = s.tmux.SendText(sess.Pane, text, sess.Socket)
	}
	if err != nil {
		s.talkForget(talk)
		return told{}, fail(502, "The message could not be typed: %v", err)
	}
	return told{master, from, text, talk, cursor}, nil
}

// talkRecord notes a message the master took in its log, as yours by voice.
func (s *Server) talkRecord(t told) error {
	if err := s.record(t.master, t.from, "voice", t.text); err != nil {
		return err
	}
	return s.st.UpdateTask(t.master.ID, store.Fields{"last": board.Said(t.text)})
}

// talkEvents streams what the master says, as Server-Sent Events: from the cursor given, or after the
// last event a client got, or else from now on.
func (s *Server) talkEvents(w http.ResponseWriter, r *http.Request) {
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("cursor")
	}
	seq, err := s.talk.after(cursor)
	if err != nil {
		respond(w, nil, err)
		return
	}
	// Through the writers that wrap this one, such as the log of hc serve -v.
	flusher := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if err := flusher.Flush(); err != nil {
		writeError(w, http.StatusInternalServerError, "This connection cannot stream")
		return
	}
	ping := time.NewTicker(s.talkPing)
	defer ping.Stop()
	for {
		events, wake := s.talk.next(seq)
		for _, ev := range events {
			if _, err := fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", s.talk.cursor(ev.seq), ev.name, ev.data); err != nil {
				return
			}
			seq = ev.seq
		}
		if len(events) > 0 {
			if flusher.Flush() != nil {
				return
			}
		}
		select {
		case <-wake:
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			if flusher.Flush() != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-s.talk.quit:
			return
		}
	}
}
