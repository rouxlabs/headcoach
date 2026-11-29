package server

import (
	"net/http"
	"strings"
)

// The master is the task you talk to by voice: one at a time carries the mark, and it follows the
// session across a /clear and hc reset, so a client never needs to know a task id.

// errNoMaster is the answer when no task carries the mark.
var errNoMaster = fail(404, "No task is the master. Make one with: hc master <task>")

// getMaster answers with the master.
func (s *Server) getMaster(r *http.Request) (any, error) {
	task, err := s.st.Master()
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, errNoMaster
	}
	view, err := s.view(task, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{"task": view}, nil
}

// setMaster puts the mark on the task the body names; self is the task of the session hc runs in.
func (s *Server) setMaster(r *http.Request) (any, error) {
	data, err := body(r)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(str(data, "task"))
	if id == "" {
		return nil, fail(400, "Name the task to make the master")
	}
	r.SetPathValue("id", id)
	task, err := s.find(r)
	if err != nil {
		return nil, err
	}
	if err := s.st.SetMaster(task.ID); err != nil {
		return nil, err
	}
	s.followMaster() // what it says from now on, not what it said before
	return s.getMaster(r)
}

// clearMaster takes the mark off: no task is the master afterwards.
func (s *Server) clearMaster(r *http.Request) (any, error) {
	if err := s.st.ClearMaster(); err != nil {
		return nil, err
	}
	s.followMaster()
	return map[string]any{"task": nil}, nil
}
