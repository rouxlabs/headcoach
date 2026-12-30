package herdr

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
	"github.com/muesli/cancelreader"

	"github.com/rouxlabs/headcoach/internal/keys"
)

// env is the environment of a herdr command: none of the HERDR_ variables of a pane hc may run in, nor TMUX.
func env() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "HERDR_") && !strings.HasPrefix(kv, "TMUX=") {
			out = append(out, kv)
		}
	}
	return out
}

// AttachCommand is the command that puts a terminal inside the agent of a pane. It runs with AttachEnv.
func AttachCommand(pane, socket string) []string {
	return []string{"env", "HERDR_SOCKET_PATH=" + socket, "herdr", "agent", "attach", pane}
}

// AttachEnv is the environment to attach with.
func AttachEnv() []string { return env() }

// BeforeDetach returns the keys typed before one that leaves, which way matches in any form a terminal
// sends it: the attached Herdr turns on the kitty keyboard protocol, or xterm's modifyOtherKeys. It says
// whether one was typed. Herdr's own detach is a prefix key that a Herdr around hc would take for itself, so
// the board's key hangs the attach client up instead: the agent runs on.
func BeforeDetach(typed []byte, way *regexp.Regexp) ([]byte, bool) {
	if at := way.FindIndex(typed); at != nil {
		return typed[:at[0]], true
	}
	return typed, false
}

// Attach runs an attach command in a terminal of its own, and passes this terminal through to it until the
// command leaves or a key that leaves a session hangs it up. It is a tea.ExecCommand, for the board.
type Attach struct {
	argv           []string
	way            *regexp.Regexp // the keys that leave
	stdin          io.Reader
	stdout, stderr io.Writer
}

// NewAttach builds an Attach on the process's own terminal, which the keys of detach leave.
func NewAttach(argv []string, detach []keys.Key) *Attach {
	return &Attach{argv: argv, way: keys.Pattern(detach), stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
}

func (a *Attach) SetStdin(r io.Reader)  { a.stdin = r }
func (a *Attach) SetStdout(w io.Writer) { a.stdout = w }
func (a *Attach) SetStderr(w io.Writer) { a.stderr = w }

// Run attaches, and returns once the attach command has left.
func (a *Attach) Run() error {
	cmd := exec.Command(a.argv[0], a.argv[1:]...)
	cmd.Env = AttachEnv()
	size := &pty.Winsize{Cols: 80, Rows: 24}
	tty, _ := a.stdin.(*os.File)
	if tty != nil && term.IsTerminal(tty.Fd()) {
		if cols, rows, err := term.GetSize(tty.Fd()); err == nil {
			size = &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
		}
		state, err := term.MakeRaw(tty.Fd())
		if err != nil {
			return err
		}
		defer term.Restore(tty.Fd(), state)
	} else {
		tty = nil
	}
	inner, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return err
	}
	defer inner.Close()

	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	defer func() { signal.Stop(resized); close(resized) }()
	go func() {
		for range resized {
			if tty != nil {
				_ = pty.InheritSize(tty, inner)
			}
		}
	}()

	// A read left waiting after the attach would eat the board's next key: it is canceled on the way out.
	input, err := cancelreader.NewReader(a.stdin)
	if err != nil {
		return err
	}
	defer input.Close()
	defer input.Cancel()
	var hungUp atomic.Bool
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := input.Read(buf)
			typed, detach := BeforeDetach(buf[:n], a.way)
			if len(typed) > 0 {
				if _, werr := inner.Write(typed); werr != nil {
					return
				}
			}
			if detach {
				hungUp.Store(true)
				_ = cmd.Process.Signal(syscall.SIGHUP)
				return
			}
			if err != nil {
				return
			}
		}
	}()
	_, _ = io.Copy(a.stdout, inner) // ends once the attach command has left
	err = cmd.Wait()
	if hungUp.Load() {
		// Pop the kitty keyboard mode Herdr pushed, in case the hang-up left it on; a pop on an empty stack does nothing.
		_, _ = io.WriteString(a.stdout, "\x1b[<u")
	}
	return err
}
