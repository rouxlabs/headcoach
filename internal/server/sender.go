package server

import (
	"net/http"
	"strings"

	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/transcript"
)

// sender is who sent a request: you, a task, or an agent the board cannot tie to a task.
type sender struct {
	kind string // board.FromYou, board.FromTask or board.FromAgent
	task string // the sending task's id, for board.FromTask
}

// caller tells who sent a request, from what the client says about where it runs. A command an
// agent runs carries its session, so its words never pass for yours; the boards send nothing.
// Anything that runs as you can reach the daemon: this keeps honest agents apart, not hostile ones.
func (s *Server) caller(r *http.Request) (sender, error) {
	sid, hint := r.Header.Get("X-HC-Session"), r.Header.Get("X-HC-Task")
	if sid != "" {
		sess, err := s.st.Session(sid)
		if err != nil {
			return sender{}, err
		}
		if sess != nil && sess.TaskID != "" {
			return sender{board.FromTask, sess.TaskID}, nil
		}
	}
	if hint != "" {
		task, err := s.st.Task(hint)
		if err != nil {
			return sender{}, err
		}
		if task != nil {
			return sender{board.FromTask, task.ID}, nil
		}
	}
	// A session the board does not know yet is still not you.
	if sid != "" || hint != "" || r.Header.Get("X-HC-Agent") != "" {
		return sender{kind: board.FromAgent}, nil
	}
	return sender{kind: board.FromYou}, nil
}

// by is how the history of a task records a move this sender made.
func (from sender) by() string {
	if from.kind == board.FromTask {
		return store.ByTask(from.task)
	}
	return from.kind
}

// name is how a line of the board names this sender: you, task 1a2b3c4d or an agent.
func (from sender) name() string {
	switch from.kind {
	case board.FromTask:
		return "task " + board.Short(from.task)
	case board.FromAgent:
		return "an agent"
	}
	return "you"
}

// label is what goes before a message from this sender to a task: from its coordinator when the
// sender is the task's parent.
func (from sender) label(to *store.Task) string {
	return board.Label(from.kind, from.task, to != nil && to.Parent != "" && to.Parent == from.task)
}

// unlabeled refuses a message from another agent that would go out without its label: a bare slash
// command would start in the session as if you typed it.
func unlabeled(label, text string) error {
	if command := board.Unlabeled(label, text); command != "" {
		return fail(403, "Only you can send %s alone: from a session, put words after it, which then carry the label", command)
	}
	return nil
}

// commandFrom refuses a slash command a session sends to a task it does not drive: it runs as if you
// typed it, and a command that ignores its arguments ignores the label there too. The parents of a task
// send it any; others send /compact, and to a session that is not running yet, a command with words.
func (s *Server) commandFrom(from sender, task *store.Task, label, text string, running bool) error {
	command := board.Command(text)
	if from.kind == board.FromYou || command == "" || board.AgentCommand(command) {
		return nil
	}
	drives, err := s.drives(from.task, task)
	if err != nil || drives {
		return err
	}
	if running {
		return fail(403, "A session sends %s only to the tasks it drives: send words with hc reply instead", command)
	}
	return unlabeled(label, text)
}

// self is the task of the session a request comes from, for an id given as "self".
func (s *Server) self(r *http.Request) (*store.Task, error) {
	from, err := s.caller(r)
	if err != nil {
		return nil, err
	}
	if from.kind != board.FromTask {
		return nil, fail(400, "self names the task of the session hc runs in, and this is not one")
	}
	return s.resolve(from.task)
}

// maxDepth is how many parents up the board looks for a loop: more than anyone nests on purpose.
const maxDepth = 64

// parentFor checks the parent a request names for a task, child, empty for a task not created yet.
// It returns the parent's full id, or an empty one to unlink. A parent cannot be the task itself, nor
// a task under it: the board shows each child under its parent, so a loop would show none of them.
func (s *Server) parentFor(r *http.Request, name, child string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		return "", nil
	}
	var (
		parent *store.Task
		err    error
	)
	if name == "self" {
		parent, err = s.self(r)
	} else {
		parent, err = s.resolve(name)
	}
	if err != nil {
		return "", err
	}
	for at, depth := parent, 0; at != nil && child != ""; depth++ {
		if at.ID == child {
			return "", fail(409, "A task cannot be under itself, nor under a task it drives")
		}
		if at.Parent == "" || depth >= maxDepth {
			break
		}
		if at, err = s.st.Task(at.Parent); err != nil {
			return "", err
		}
	}
	return parent.ID, nil
}

// drives tells whether the task parent drives task: it is its parent, its parent's parent, and so on.
func (s *Server) drives(parent string, task *store.Task) (bool, error) {
	if parent == "" {
		return false, nil
	}
	at := task
	for depth := 0; at != nil && at.Parent != "" && depth < maxDepth; depth++ {
		if at.Parent == parent {
			return true, nil
		}
		var err error
		if at, err = s.st.Task(at.Parent); err != nil {
			return false, err
		}
	}
	return false, nil
}

// pressesFrom refuses the keys of a session in a task it does not drive, at any depth: they carry no
// label, and answer a permission prompt or a dialog as you would.
func (s *Server) pressesFrom(from sender, task *store.Task) error {
	if from.kind == board.FromYou {
		return nil
	}
	drives, err := s.drives(from.task, task)
	if err != nil {
		return err
	}
	if !drives {
		return fail(403, "A session presses keys only in the tasks it drives: send words with hc reply instead")
	}
	return nil
}

// record keeps a message the board typed into a task's session, with who sent it.
func (s *Server) record(task *store.Task, from sender, kind, text string) error {
	return s.st.AddMessage(store.Message{TaskID: task.ID, Sender: from.kind, SenderTask: from.task, Kind: kind, Text: text})
}

// squeezed is a text on one line, its whitespace squeezed: how a log turn and the message it shows compare.
func squeezed(text string) string { return strings.Join(strings.Fields(text), " ") }

// senders names who sent each turn of a log that the board typed for another agent. A turn whose label
// matches no message the board delivered stays yours: the label was typed by hand.
func senders(log []transcript.Turn, sent []store.Message) {
	for i := range log {
		turn := &log[i]
		if turn.Who != "you" {
			continue
		}
		from, _ := board.SplitLabel(turn.Text)
		if from == "" {
			continue
		}
		shown := squeezed(strings.TrimSuffix(turn.Text, "…"))
		for j := len(sent) - 1; j >= 0; j-- {
			if sent[j].Sender != board.FromYou && strings.HasPrefix(squeezed(sent[j].Text), shown) {
				turn.From = from
				break
			}
		}
	}
}
