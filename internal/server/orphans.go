package server

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"

	"github.com/rouxlabs/headcoach/internal/api"
	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/store"
)

// orphans lists the panes of the board's own tmux that hold no task's session: a task deleted while its
// session ran, or a session the board lost track of. Nobody sees them until they attach.
func (s *Server) orphans() ([]api.Orphan, error) {
	out := []api.Orphan{}
	if !s.cfg.PrivateTmux {
		return out, nil
	}
	socket := s.cfg.TmuxSocket()
	for pane := range s.tmux.Panes(socket) {
		orphan := api.Orphan{Pane: pane}
		var (
			sid, cwd string
			task     sql.NullString
			started  float64
		)
		err := s.st.QueryRow("SELECT s.session_id, s.cwd, s.started_at, t.id FROM sessions s"+
			" LEFT JOIN tasks t ON t.id = s.task_id WHERE s.socket = ? AND s.pane = ?"+
			" ORDER BY s.live DESC, s.started_at DESC LIMIT 1", socket, pane).Scan(&sid, &cwd, &started, &task)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		case task.Valid:
			continue
		default:
			orphan.SessionID, orphan.Cwd = sid, cwd
			orphan.Age = int(store.Now() - started)
		}
		out = append(out, orphan)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Age > out[j].Age })
	return out, nil
}

func (s *Server) listOrphans(r *http.Request) (any, error) {
	list, err := s.orphans()
	return map[string]any{"orphans": list}, err
}

// endOrphans closes the panes that orphans lists, or only the one named by the pane parameter. Only you do:
// no task holds them, so no session drives them.
func (s *Server) endOrphans(r *http.Request) (any, error) {
	from, err := s.caller(r)
	if err != nil {
		return nil, err
	}
	if from.kind != board.FromYou {
		return nil, fail(403, "Only you end the sessions without a task: ask your user to run hc rm --orphans")
	}
	list, err := s.orphans()
	if err != nil {
		return nil, err
	}
	only := r.URL.Query().Get("pane")
	ended := []api.Orphan{}
	for _, orphan := range list {
		if only != "" && orphan.Pane != only {
			continue
		}
		s.tmux.KillPane(orphan.Pane, s.cfg.TmuxSocket())
		_, err := s.st.Exec("UPDATE sessions SET live = 0, ended_at = ? WHERE socket = ? AND pane = ? AND live = 1",
			store.Now(), s.cfg.TmuxSocket(), orphan.Pane)
		if err != nil {
			return nil, err
		}
		ended = append(ended, orphan)
	}
	if only != "" && len(ended) == 0 {
		return nil, fail(404, "No session of the board's tmux in pane '%s' is without a task", only)
	}
	return map[string]any{"ended": ended}, nil
}
