package server

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/config"
	"github.com/rouxlabs/headcoach/internal/herdr"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/transcript"
)

const (
	// sweepEvery is how often the daemon looks for sessions whose process is gone without a word.
	sweepEvery = 45 * time.Second
	// sweepGrace is how long a new session may run before it has written its pid file.
	sweepGrace = 60
	// pidFilesFresh is how recently Claude Code must have written a config dir's pid files for a missing
	// one to say that a session is gone: an older Claude Code may have left the folder and stopped.
	pidFilesFresh = 7 * 24 * time.Hour
)

// RunSweep tidies the board until stop is closed: once right away, then every sweepEvery. It closes the
// sessions whose process is gone, hides what stayed long enough in Done, and moves what shipped to Done.
// A board needs no client open for it.
func (s *Server) RunSweep(stop <-chan struct{}) {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		if err := s.Sweep(time.Now()); err != nil {
			log.Printf("sweep: %v", err)
		}
		if err := s.ShipCheck(); err != nil {
			log.Printf("review: %v", err)
		}
		if err := s.NameOlderTasks(); err != nil {
			log.Printf("titles: %v", err)
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// Sweep closes the sessions that ended without a SessionEnd: killed, crashed, or a probe that never ran,
// with what closing them does to their task, and parks the tasks left waiting on you by sessions that
// ended unseen. Then it hides the tasks in Done for longer than done_hide_after, and deletes the blank
// tasks no session holds any more.
func (s *Server) Sweep(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := float64(now.UnixNano()) / 1e9
	s.lastReconcile = 0
	if err := s.reconcile(); err != nil {
		return err
	}
	if err := s.sweepSessions(at); err != nil {
		return err
	}
	if err := s.board.ParkLeftovers(); err != nil {
		return err
	}
	if s.cfg.DoneHideAfter > 0 {
		if _, err := s.st.HideDone(at - s.cfg.DoneHideAfter.Seconds()); err != nil {
			return err
		}
	}
	blank, err := s.st.Tasks("WHERE source = 'session' AND state = 'backlog' AND prompt = '' AND title = ?"+
		" AND id NOT IN (SELECT task_id FROM sessions WHERE live = 1 AND task_id IS NOT NULL)", board.Cleared)
	if err != nil {
		return err
	}
	for _, task := range blank {
		if _, err := s.removeTask(task.ID); err != nil {
			return err
		}
	}
	return nil
}

// namedPerSweep is how many tasks from before titles came from Claude Code one sweep names.
const namedPerSweep = 10

// NameOlderTasks names the tasks from before titles came from Claude Code, a few at a time: a task that
// never runs again sends no hook to name it. It reads their transcripts without the lock.
func (s *Server) NameOlderTasks() error {
	s.mu.Lock()
	rows, err := s.st.Query("SELECT id, coalesce((SELECT transcript_path FROM sessions WHERE task_id = tasks.id"+
		" ORDER BY started_at DESC LIMIT 1), '') FROM tasks WHERE titled < 0 LIMIT ?", namedPerSweep)
	paths := map[string]string{}
	for err == nil && rows.Next() {
		var id, path string
		if err = rows.Scan(&id, &path); err == nil {
			paths[id] = path
		}
	}
	if rows != nil {
		rows.Close()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	found := map[string]transcript.Titles{}
	for id, path := range paths {
		if path != "" {
			found[id], _ = s.ReadTitles(path, -1)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range paths {
		if _, err := s.board.Retitle(id, found[id].AI, found[id].Custom); err != nil {
			return err
		}
	}
	return nil
}

// sweepSessions closes the live sessions whose Claude Code process is gone. Claude Code keeps a pid file
// per running process in its config dir's sessions folder: a session is alive while one names it and its
// process runs. Doubt keeps a session live: a pid file it may not have written yet, a config dir without
// pid files, or a pane of tmux or Herdr that still holds it.
func (s *Server) sweepSessions(now float64) error {
	live, err := s.st.Sessions("WHERE live = 1")
	if err != nil {
		return err
	}
	alive, kept := claudeProcesses(s.configDirs(live))
	panes := map[string]map[string]bool{}
	agents := map[string]map[string]herdr.Agent{}
	for i := range live {
		sess := &live[i]
		dir := sess.ConfigDir
		if dir == "" {
			dir = s.ClaudeDir
		}
		if now-sess.StartedAt < sweepGrace || alive[sess.SessionID] || !kept[config.RealPath(dir)] {
			continue
		}
		if sess.Pane != "" {
			if _, ok := panes[sess.Socket]; !ok {
				panes[sess.Socket] = s.tmux.Panes(sess.Socket)
			}
			held, err := s.holdsPane(sess, panes[sess.Socket][sess.Pane])
			if err != nil || held {
				if err != nil {
					return err
				}
				continue
			}
		}
		if sess.HerdrPane != "" {
			if _, ok := agents[sess.HerdrSocket]; !ok {
				agents[sess.HerdrSocket] = s.Herdr.Agents(sess.HerdrSocket)
			}
			pane, err := s.herdrPaneIn(sess, agents[sess.HerdrSocket])
			if errors.Is(err, errHerdrUnsure) || pane != "" {
				continue
			}
			if err != nil {
				return err
			}
		}
		if err := s.board.CloseSession(sess.SessionID); err != nil {
			return err
		}
	}
	return nil
}

// configDirs are the Claude Code config dirs whose pid files can tell about these sessions.
func (s *Server) configDirs(sessions []store.Session) []string {
	dirs := []string{s.ClaudeDir}
	for i := range sessions {
		dirs = append(dirs, sessions[i].ConfigDir)
	}
	return dirs
}

// holdsPane tells whether a session's tmux pane, which exists or not, still holds it: a pane runs one
// session at a time, so a live one started there after it took its place.
func (s *Server) holdsPane(sess *store.Session, exists bool) (bool, error) {
	if !exists {
		return false, nil
	}
	newer, err := s.st.Sessions("WHERE socket = ? AND pane = ? AND live = 1 AND started_at > ? LIMIT 1",
		sess.Socket, sess.Pane, sess.StartedAt)
	return len(newer) == 0, err
}

// claudeProcesses reads the pid files of the given Claude Code config dirs. It returns the session ids
// whose process runs, and the config dirs, resolved, whose pid files tell: where Claude Code wrote one
// lately, a session without one has no process.
func claudeProcesses(dirs []string) (alive, kept map[string]bool) {
	alive, kept = map[string]bool{}, map[string]bool{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		dir = config.RealPath(dir)
		if _, seen := kept[dir]; seen {
			continue
		}
		folder := filepath.Join(dir, "sessions")
		info, err := os.Stat(folder)
		kept[dir] = err == nil && info.IsDir() && time.Since(info.ModTime()) < pidFilesFresh
		if !kept[dir] {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(folder, "*.json"))
		for _, file := range files {
			raw, err := os.ReadFile(file)
			var pid struct {
				PID       int    `json:"pid"`
				SessionID string `json:"sessionId"`
			}
			if err != nil || json.Unmarshal(raw, &pid) != nil || pid.SessionID == "" {
				continue
			}
			if running(pid.PID) {
				alive[pid.SessionID] = true
			}
		}
	}
	return alive, kept
}

// running tells whether a process of that id runs, whoever owns it.
func running(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
