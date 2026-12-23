package tui

import (
	"io"
	"os"
	"strings"
	"sync"
)

// graphicsEnv tells the command of a plugin that the images it draws with the kitty graphics
// protocol reach the board's terminal.
const graphicsEnv = "HC_GRAPHICS"

// heldMax is the most bytes of images kept while the terminal is handed over, what goes past it
// is dropped.
const heldMax = 32 << 20

// terminalFile is what bubbletea takes for a terminal, such as os.Stdout.
type terminalFile interface {
	io.ReadWriteCloser
	Fd() uintptr
}

// terminal is the board's terminal when a plugin passes images on: the frames of the board and the
// images go through it, one whole write at a time.
type terminal struct {
	file terminalFile
	tmux bool // the board runs in tmux, which passes on what is wrapped for it only

	mu   sync.Mutex
	away bool   // a session or a diff has the terminal
	held []byte // the images of that time, written when it is back
}

func newTerminal(file terminalFile) *terminal {
	return &terminal{file: file, tmux: os.Getenv("TMUX") != ""}
}

func (t *terminal) Read(p []byte) (int, error) { return t.file.Read(p) }
func (t *terminal) Close() error               { return t.file.Close() }
func (t *terminal) Fd() uintptr                { return t.file.Fd() }

func (t *terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.file.Write(p)
}

// pass writes a sequence of a plugin to the terminal, or keeps it while the terminal is away.
func (t *terminal) pass(seq string) {
	if t.tmux {
		seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case !t.away:
		_, _ = io.WriteString(t.file, seq)
	case len(t.held)+len(seq) <= heldMax:
		t.held = append(t.held, seq...)
	}
}

// handOver keeps the images back while something else draws on the terminal, and takeBack writes
// them. Both do nothing on a board that passes no images on.
func (t *terminal) handOver() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.away = true
}

func (t *terminal) takeBack() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.held) > 0 {
		_, _ = t.file.Write(t.held)
	}
	t.away, t.held = false, nil
}

// passImages gives pass the kitty graphics sequences the program prints, in the order of its
// output: the virtual terminal calls it under mu, within a Write. It is set before run.
func (s *embedded) passImages(pass func(string)) {
	s.emu.RegisterApcHandler(func(data []byte) bool {
		if !passable(data) {
			return false
		}
		pass("\x1b_" + string(data) + "\x1b\\")
		return true
	})
}

// passable is whether the inside of a sequence is a graphics command that may go to the board's
// terminal: one it does not answer, q=2, as the answer would land in the board's keys, with its
// data in the sequence, no t or t=d, as a file is not a plugin's to hand to the terminal, and in
// printable ASCII only. One that shows a picture, a=T or a=p, shows it as a virtual one, U=1: else
// the picture lands at the board's own cursor, over the board.
func passable(data []byte) bool {
	if len(data) == 0 || data[0] != 'G' {
		return false
	}
	for _, b := range data {
		if b < ' ' || b > '~' {
			return false
		}
	}
	control, _, _ := strings.Cut(string(data[1:]), ";")
	quiet, shows, virtual := false, false, false
	for pair := range strings.SplitSeq(control, ",") {
		switch key, value, _ := strings.Cut(pair, "="); key {
		case "q":
			if value != "2" {
				return false
			}
			quiet = true
		case "t":
			if value != "d" {
				return false
			}
		case "a":
			shows = value == "T" || value == "p"
		case "U":
			virtual = value == "1"
		}
	}
	return quiet && (virtual || !shows)
}
