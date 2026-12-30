package tui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	vt "charm.land/cvt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/rouxlabs/headcoach/internal/keys"
	"github.com/rouxlabs/headcoach/internal/tmux"
)

// redraw is the shortest time between two frames of an embedded session: output that streams in
// faster is drawn once per frame, so typing stays smooth.
const redraw = 16 * time.Millisecond

const (
	// holdWait is how long the end of what a session printed waits for the rest of its last character.
	holdWait = 5 * time.Millisecond
	// maxHeld is the most bytes that wait: a longer end is no character.
	maxHeld = 64
)

type (
	// embedMsg carries the command that attaches to a session, to run inside the board's frame.
	embedMsg struct {
		taskID string
		argv   []string
		env    []string
		dir    string
	}
	// embedFrameMsg says an embedded session has drawn something since the last frame.
	embedFrameMsg struct{ s *embedded }
	// embedEndMsg says the attach command of an embedded session has left.
	embedEndMsg struct{ s *embedded }
)

// embedded is a session drawn inside the board's frame: its attach command runs in a terminal of its
// own, and a virtual terminal keeps its screen.
type embedded struct {
	taskID string
	plugin string    // the plugin whose command runs here, empty for a session
	cmd    *exec.Cmd // nil in tests
	tty    *os.File  // the pty of cmd, nil in tests
	in     io.Writer // where the keys go: the pty

	mu      sync.Mutex
	emu     *vt.Emulator
	blurred bool          // the program does not have the focus, under mu
	held    []byte        // the end of what the program printed, not yet given to emu
	reads   int           // how many reads there were, so that a late timer knows its bytes are gone
	timer   *time.Timer   // gives emu the held bytes when no read follows
	wait    time.Duration // how long it waits

	dirty  chan struct{} // the screen changed since the last frame
	done   chan struct{} // the attach command left
	hungUp atomic.Bool
	// waiting is whether a next is on its way: one at a time. Only Update touches it.
	waiting bool
	err     error // how the command ended, set before done closes
}

// startEmbed runs argv in a pty of cols by rows, and keeps its screen.
func startEmbed(taskID string, argv, env []string, dir string, cols, rows int, images func(string)) (*embedded, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = embedEnv(env)
	if images != nil {
		cmd.Env = append(cmd.Env, graphicsEnv+"=kitty")
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		cmd.Dir = dir
	}
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	s := blankEmbedded(taskID, tty, cols, rows)
	s.cmd, s.tty = cmd, tty // before run, whose reader looks at them
	if images != nil {
		s.passImages(images)
	}
	s.run(tty)
	return s, nil
}

// withoutHint drops the way out tmux shows on entry from an attach command: the board's frame says it.
func withoutHint(command []string) []string {
	if !tmux.Hinted(command) {
		return command
	}
	return command[:len(command)-tmux.HintWords]
}

// embedEnv is the environment of an embedded attach: the terminal it runs in is the board's virtual
// terminal, not the one the board runs in, and what says which terminal that is goes.
func embedEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		if !slices.ContainsFunc(outerTerminal, func(prefix string) bool { return strings.HasPrefix(kv, prefix) }) {
			out = append(out, kv)
		}
	}
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// outerTerminal starts the variables about the terminal the board runs in.
var outerTerminal = []string{"TERM=", "COLORTERM=", "TERM_PROGRAM", "KITTY_WINDOW_ID=", "KITTY_PID=", "GHOSTTY_", graphicsEnv + "="}

// newEmbedded draws what out prints on a virtual terminal of cols by rows, and sends what the
// terminal answers, and the keys, to in.
func newEmbedded(taskID string, out io.Reader, in io.Writer, cols, rows int) *embedded {
	s := blankEmbedded(taskID, in, cols, rows)
	s.run(out)
	return s
}

// blankEmbedded is an embedded session that reads nothing yet.
func blankEmbedded(taskID string, in io.Writer, cols, rows int) *embedded {
	s := &embedded{taskID: taskID, in: in, emu: vt.NewEmulator(cols, rows), wait: holdWait,
		dirty: make(chan struct{}, 1), done: make(chan struct{})}
	// A program takes it that it has the focus until told otherwise: one that asks for the changes
	// while it does not have it is told at once. The callback runs under mu, within a Write.
	s.emu.SetCallbacks(vt.Callbacks{EnableMode: func(mode ansi.Mode) {
		if mode == ansi.ModeFocusEvent && s.blurred {
			s.emu.Blur()
		}
	}})
	return s
}

// run draws what out prints, and sends what the terminal answers, and the keys, to the program.
func (s *embedded) run(out io.Reader) {
	go func() { // the keys, and the answers of the terminal to the program's queries
		_, _ = io.Copy(s.in, s.emu)
	}()
	go func() {
		defer close(s.done)
		buf := make([]byte, 32*1024)
		for {
			n, err := out.Read(buf)
			if n > 0 {
				s.feed(buf[:n])
			}
			if err != nil {
				break
			}
		}
		s.release(s.reads) // nothing follows: no wait
		if s.cmd != nil {
			s.err = s.cmd.Wait()
		}
		if s.tty != nil {
			s.mu.Lock()
			_ = s.tty.Close()
			s.mu.Unlock()
		}
	}()
}

// feed gives the terminal what the program printed, all but an end that may go on in the next read.
func (s *embedded) feed(p []byte) {
	s.mu.Lock()
	s.reads++
	if s.timer != nil {
		s.timer.Stop()
	}
	s.held = append(s.held, p...)
	n := len(s.held) - holdBack(s.held)
	_, _ = s.emu.Write(s.held[:n])
	s.held = append(s.held[:0], s.held[n:]...)
	if len(s.held) > 0 {
		read := s.reads
		s.timer = time.AfterFunc(s.wait, func() { s.release(read) })
	}
	s.mu.Unlock()
	if n > 0 {
		s.changed()
	}
}

// release gives the terminal the held bytes, unless a read came since the one numbered read.
func (s *embedded) release(read int) {
	s.mu.Lock()
	late := read != s.reads || len(s.held) == 0
	if !late {
		_, _ = s.emu.Write(s.held)
		s.held = s.held[:0]
	}
	s.mu.Unlock()
	if !late {
		s.changed()
	}
}

// changed asks for a frame.
func (s *embedded) changed() {
	select {
	case s.dirty <- struct{}{}:
	default:
	}
}

// holdBack is how many bytes at the end of p may be a character that goes on in the next read: a
// code point not finished, and the character before it, or a last character outside ASCII, which a
// mark, a joiner or another code point may still follow. The terminal joins the code points of a
// character only within one write, so it takes the character whole, as it counts characters itself.
// Known limit: an ASCII letter whose mark comes in the next read is still cut; the letter was
// written before the mark was seen.
func holdBack(p []byte) int {
	end := len(p) // of the finished code points
	for i := len(p) - 1; i >= max(0, len(p)-utf8.UTFMax); i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				end = i
			}
			break
		}
	}
	start := max(0, end-1) // the last ASCII byte, where a character starts for sure
	for start > 0 && p[start] >= utf8.RuneSelf {
		start--
	}
	var last []byte
	for rest := p[start:end]; len(rest) > 0; {
		cluster, _ := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if len(cluster) == 0 {
			break
		}
		last, rest = cluster, rest[len(cluster):]
	}
	n := len(p) - end
	if n > 0 || bytes.ContainsFunc(last, func(r rune) bool { return r >= utf8.RuneSelf }) {
		n += len(last)
	}
	if n > maxHeld {
		return 0
	}
	return n
}

// next waits for the next frame to draw, at most one per redraw, or for the end of the session.
func (s *embedded) next() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-s.dirty:
		case <-s.done:
			return embedEndMsg{s}
		}
		time.Sleep(redraw) // what streams in meanwhile joins this frame
		return embedFrameMsg{s}
	}
}

// await asks for the next frame, unless that is asked for already.
func (s *embedded) await() tea.Cmd {
	if s.waiting {
		return nil
	}
	s.waiting = true
	return s.next()
}

// gone is whether the command has left.
func (s *embedded) gone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// resize gives the session a screen of cols by rows.
func (s *embedded) resize(cols, rows int) {
	cols, rows = max(1, cols), max(1, rows)
	s.mu.Lock()
	if s.emu.Width() == cols && s.emu.Height() == rows {
		s.mu.Unlock()
		return
	}
	s.emu.Resize(cols, rows)
	defer s.mu.Unlock()
	if s.tty != nil {
		_ = pty.Setsize(s.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	}
}

// hangUpWait is how long a command has to leave after the hang-up, before it is killed. Tests
// shorten it.
var hangUpWait = 2 * time.Second

// hangUp leaves what the frame shows: the command is hung up, with what it started, and killed when
// it ignores that. Of a session that is the attach command only, the agent runs on.
func (s *embedded) hangUp() {
	s.hungUp.Store(true)
	select {
	case <-s.done: // it left already: its process id may be another's by now
	default:
		if s.cmd != nil && s.cmd.Process != nil {
			// The pty made the command the leader of a process group of its own.
			pid, wait := s.cmd.Process.Pid, hangUpWait
			_ = syscall.Kill(-pid, syscall.SIGHUP)
			go func() {
				select {
				case <-s.done:
				case <-time.After(wait):
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				}
			}()
		}
	}
	_ = s.emu.Close()
}

// focus tells the program that it got the focus, or lost it, once for each change. The virtual
// terminal drops it when the program did not ask.
func (s *embedded) focus(has bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blurred != has {
		return
	}
	s.blurred = !has
	if has {
		s.emu.Focus()
	} else {
		s.emu.Blur()
	}
}

// syncFocus gives what the frame shows the focus, or takes it: a session has it when the terminal
// has it, a plugin only once it is entered too.
func (m model) syncFocus() {
	if m.session != nil {
		m.session.focus(!m.blurred && (m.session.plugin == "" || m.view == viewEmbed))
	}
}

// lines is the screen of the session, one string per row, the cursor drawn in reverse where it shows.
func (s *embedded) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos := s.emu.CursorPosition()
	var saved *uv.Cell
	if !s.emu.CursorHidden() {
		if cell := s.emu.CellAt(pos.X, pos.Y); cell != nil {
			saved = cell.Clone()
			shown := cell.Clone()
			if shown.Content == "" {
				shown.Content, shown.Width = " ", 1
			}
			shown.Style.Attrs |= uv.AttrReverse
			s.emu.SetCell(pos.X, pos.Y, shown)
		}
	}
	screen := s.emu.Render()
	if saved != nil {
		s.emu.SetCell(pos.X, pos.Y, saved)
	}
	return strings.Split(screen, "\n")
}

// key sends a key to the session.
func (s *embedded) key(msg tea.KeyMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg.Paste {
		s.emu.Paste(string(msg.Runes))
		return
	}
	prefix := ""
	if msg.Alt {
		prefix = "\x1b"
	}
	switch {
	case msg.Type == tea.KeyRunes:
		s.emu.SendText(prefix + string(msg.Runes))
	case msg.Type == tea.KeySpace:
		s.emu.SendText(prefix + " ")
	case msg.Type >= 0 && msg.Type < 0x20 || msg.Type == tea.KeyBackspace:
		s.emu.SendText(prefix + string(rune(msg.Type)))
	default:
		if k, ok := specialKeys[msg.Type]; ok {
			if msg.Alt {
				k.Mod |= uv.ModAlt
			}
			s.emu.SendKey(k)
		}
	}
}

// specialKeys are the keys that send a sequence, which the virtual terminal encodes for the modes
// the program set, such as the application cursor keys.
var specialKeys = map[tea.KeyType]uv.KeyPressEvent{
	tea.KeyUp: {Code: uv.KeyUp}, tea.KeyDown: {Code: uv.KeyDown},
	tea.KeyRight: {Code: uv.KeyRight}, tea.KeyLeft: {Code: uv.KeyLeft},
	tea.KeyShiftUp: {Code: uv.KeyUp, Mod: uv.ModShift}, tea.KeyShiftDown: {Code: uv.KeyDown, Mod: uv.ModShift},
	tea.KeyShiftRight: {Code: uv.KeyRight, Mod: uv.ModShift}, tea.KeyShiftLeft: {Code: uv.KeyLeft, Mod: uv.ModShift},
	tea.KeyCtrlUp: {Code: uv.KeyUp, Mod: uv.ModCtrl}, tea.KeyCtrlDown: {Code: uv.KeyDown, Mod: uv.ModCtrl},
	tea.KeyCtrlRight: {Code: uv.KeyRight, Mod: uv.ModCtrl}, tea.KeyCtrlLeft: {Code: uv.KeyLeft, Mod: uv.ModCtrl},
	tea.KeyCtrlShiftUp: {Code: uv.KeyUp, Mod: uv.ModCtrl | uv.ModShift}, tea.KeyCtrlShiftDown: {Code: uv.KeyDown, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftRight: {Code: uv.KeyRight, Mod: uv.ModCtrl | uv.ModShift}, tea.KeyCtrlShiftLeft: {Code: uv.KeyLeft, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyHome: {Code: uv.KeyHome}, tea.KeyEnd: {Code: uv.KeyEnd},
	tea.KeyShiftHome: {Code: uv.KeyHome, Mod: uv.ModShift}, tea.KeyShiftEnd: {Code: uv.KeyEnd, Mod: uv.ModShift},
	tea.KeyCtrlHome: {Code: uv.KeyHome, Mod: uv.ModCtrl}, tea.KeyCtrlEnd: {Code: uv.KeyEnd, Mod: uv.ModCtrl},
	tea.KeyCtrlShiftHome: {Code: uv.KeyHome, Mod: uv.ModCtrl | uv.ModShift}, tea.KeyCtrlShiftEnd: {Code: uv.KeyEnd, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyPgUp: {Code: uv.KeyPgUp}, tea.KeyPgDown: {Code: uv.KeyPgDown},
	tea.KeyCtrlPgUp: {Code: uv.KeyPgUp, Mod: uv.ModCtrl}, tea.KeyCtrlPgDown: {Code: uv.KeyPgDown, Mod: uv.ModCtrl},
	tea.KeyDelete: {Code: uv.KeyDelete}, tea.KeyInsert: {Code: uv.KeyInsert},
	tea.KeyShiftTab: {Code: uv.KeyTab, Mod: uv.ModShift},
	tea.KeyF1:       {Code: uv.KeyF1}, tea.KeyF2: {Code: uv.KeyF2}, tea.KeyF3: {Code: uv.KeyF3}, tea.KeyF4: {Code: uv.KeyF4},
	tea.KeyF5: {Code: uv.KeyF5}, tea.KeyF6: {Code: uv.KeyF6}, tea.KeyF7: {Code: uv.KeyF7}, tea.KeyF8: {Code: uv.KeyF8},
	tea.KeyF9: {Code: uv.KeyF9}, tea.KeyF10: {Code: uv.KeyF10}, tea.KeyF11: {Code: uv.KeyF11}, tea.KeyF12: {Code: uv.KeyF12},
}

// mouse sends a mouse event at cell x, y of the session's screen. The virtual terminal drops it
// when the program did not ask for the mouse.
func (s *embedded) mouse(msg tea.MouseMsg, x, y int) {
	m := uv.Mouse{X: x, Y: y, Button: uv.MouseButton(msg.Button)}
	if msg.Shift {
		m.Mod |= uv.ModShift
	}
	if msg.Alt {
		m.Mod |= uv.ModAlt
	}
	if msg.Ctrl {
		m.Mod |= uv.ModCtrl
	}
	var ev uv.MouseEvent
	switch {
	case tea.MouseEvent(msg).IsWheel():
		ev = uv.MouseWheelEvent(m)
	case msg.Action == tea.MouseActionRelease:
		ev = uv.MouseReleaseEvent(m)
	case msg.Action == tea.MouseActionMotion:
		ev = uv.MouseMotionEvent(m)
	default:
		ev = uv.MouseClickEvent(m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emu.SendMouse(ev)
}

// footRows is how many rows the session gets beyond the frame, for its footer: the lines under the
// input box of Claude Code, its status line and its mode line, which the borders of the frame show.
const footRows = 2

// frameSize is the inside of the board's frame, under the header and the blank line that parts them,
// and above the bottom line.
func (m model) frameSize() (cols, rows int) {
	return max(10, m.width-2), max(1, m.height-frameTop-3)
}

// frameTop is the row of the frame's top border: a blank line under the header gives it air.
const frameTop = headerHeight + 1

// inFrame is the cell of the frame drawn at this cell of the screen, if it is inside the frame.
func (m model) inFrame(x, y int) (int, int, bool) {
	cols, rows := m.frameSize()
	x, y = x-1, y-frameTop-1
	return x, y, x >= 0 && x < cols && y >= 0 && y < rows
}

// embedSize is the screen an embedded session gets: the frame, and the rows of its footer. A
// plugin gets the frame only: it has no footer to move to the borders.
func (m model) embedSize() (cols, rows int) {
	cols, rows = m.frameSize()
	if m.session != nil && m.session.plugin != "" {
		return cols, rows
	}
	return cols, rows + footRows
}

// split cuts the screen of a session into what the frame shows, rows lines anchored at the bottom,
// and the footer its borders show: the lines under the last rule near the bottom, the bottom border
// of Claude Code's input box, when there are a few of them. top is the row of the screen the
// frame's first line shows; it is negative when the frame starts with blank lines.
func split(screen []string, rows int, moveFooter bool) (frame, footer []string, top int) {
	body := screen
	if moveFooter {
		for i := len(screen) - 1; i >= max(0, len(screen)-footerSearch); i-- {
			if !isRule(escapes.ReplaceAllString(screen[i], "")) {
				continue
			}
			var shown []string
			for _, line := range screen[i+1:] {
				if strings.TrimSpace(escapes.ReplaceAllString(line, "")) != "" {
					shown = append(shown, line)
				}
			}
			if len(shown) > 0 && len(shown) <= maxFooter {
				body, footer = screen[:i+1], shown
			}
			break
		}
	}
	// Blank rows at the bottom give way first, so that a screen with little on it starts at the top.
	for len(body) > rows && strings.TrimSpace(escapes.ReplaceAllString(body[len(body)-1], "")) == "" {
		body = body[:len(body)-1]
	}
	top = len(body) - rows
	if top >= 0 {
		return body[top:], footer, top
	}
	return append(make([]string, -top, rows), body...), footer, top
}

// maxFooter is the most lines a footer moved to the borders has, one for each: more, such as a list
// under the input box, stays in the frame. The rule is looked for among the last footerSearch rows,
// which leaves room for blank lines between it and the footer.
const (
	maxFooter    = 2
	footerSearch = 6
)

// isRule is a line drawn across the screen, such as a border of Claude Code's input box.
func isRule(line string) bool {
	line = strings.TrimSpace(line)
	return len([]rune(line)) >= 20 && strings.Trim(line, "─") == ""
}

// embedUpdate handles the messages of an embedded session, and the keys and the mouse while one is
// shown; took is false for any other message.
func (m model) embedUpdate(msg tea.Msg) (_ model, _ tea.Cmd, took bool) {
	switch msg := msg.(type) {
	case embedMsg:
		var left tea.Cmd
		switch {
		case m.pluginTab != "":
			left = m.leavePlugin()
		case m.session != nil:
			m.session.hangUp()
			m.session = nil // the size is that of a session, whatever showed before
		}
		cols, rows := m.embedSize()
		s, err := startEmbed(msg.taskID, msg.argv, msg.env, msg.dir, cols, rows, nil)
		if err != nil {
			m.say("The session could not be entered: "+err.Error(), true)
			return m, left, true
		}
		m.session, m.view = s, viewEmbed
		return m, tea.Batch(left, s.await()), true
	case embedFrameMsg:
		msg.s.waiting = false
		if msg.s != m.session {
			return m, nil, true // a session already left, or a plugin in the background
		}
		return m, msg.s.await(), true
	case embedEndMsg:
		if s := msg.s; s.plugin != "" {
			if m.running[s.plugin] != s {
				return m, nil, true // dropped already, at a visit of its tab
			}
			m.dropPlugin(s)
			if s != m.session {
				var cmd tea.Cmd
				if i := m.pluginIndex(s.plugin); i >= 0 {
					cmd = m.readStatus(m.plugins[i]) // read when the command ends, shown or not
				}
				return m, cmd, true
			}
			cmd := m.leavePlugin()
			return m, tea.Batch(cmd, m.poll()), true
		}
		if msg.s != m.session {
			return m, nil, true
		}
		m, cmd := m.leaveEmbed()
		return m, cmd, true
	case tea.KeyMsg:
		if m.session == nil || m.view != viewEmbed {
			return m, nil, false
		}
		if m.keymap.Is(keys.Detach, keyOf(msg)) {
			if m.session.plugin != "" {
				m.view = viewBoard // the keys are the board's again, the command runs on
				return m, nil, true
			}
			m.session.hangUp()
			m, cmd := m.leaveEmbed()
			return m, cmd, true
		}
		m.session.key(msg)
		return m, nil, true
	case tea.MouseMsg:
		if m.session == nil || m.view != viewEmbed {
			return m, nil, false
		}
		if x, y, inside := m.inFrame(msg.X, msg.Y); inside {
			_, rows := m.frameSize()
			_, _, top := split(m.session.lines(), rows, m.session.plugin == "")
			if y+top >= 0 {
				m.session.mouse(msg, x, y+top)
			}
			return m, nil, true
		}
		return m, nil, false // the rest of the screen is the board's: the buttons of the player
	case tea.FocusMsg, tea.BlurMsg:
		_, m.blurred = msg.(tea.BlurMsg)
		return m, nil, true
	}
	return m, nil, false
}

// leaveEmbed goes back to the board, on the row of the session that was shown, and polls it.
func (m model) leaveEmbed() (model, tea.Cmd) {
	m.jump = m.session.taskID
	m.session = nil
	if m.view == viewSwitch { // the switcher stays, over the table from now on
		m.switchBack = viewBoard
	} else {
		m.view = viewBoard
	}
	m.rebuild()
	return m, m.poll()
}

// sessionFacts are the lines the header shows about an embedded session, from the board's own
// knowledge of its task: which it is, who runs it where, and in which repository.
func (m model) sessionFacts() []string {
	t := m.taskByID(m.session.taskID)
	if t == nil {
		return []string{}
	}
	pair := func(name, value string, style lipgloss.Style) string {
		if value == "" {
			value, style = "-", dim
		}
		return render([]cell{c(fmt.Sprintf("%-9s", name+":"), accent), c(value, style)})
	}
	return []string{
		pair("Task", t.Short+"  "+t.Title, plain),
		pair("Profile", t.Profile, stateStyles["review"]),
		pair("Host", localHost(), plain),
		pair("Repo", t.Repo, stateStyles["parked"]),
		pair("Branch", t.Branch, stateStyles["running"]),
		pair("Dir", homeShort(t.Cwd), dim),
	}
}

// homeShort writes a path under the home folder from ~.
func homeShort(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + path[len(home):]
	}
	return path
}

// localHost is user@host of this computer, where the board's sessions run.
var localHost = sync.OnceValue(func() string {
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return name + "@" + host
})

// trailing is the end of a line of the screen that shows nothing: spaces, and the styles around them.
var trailing = regexp.MustCompile(`(\s|\x1b\[[0-9;:]*m)+$`)

// leading is the start of a line of the screen up to its first space: styles, then spaces.
var leading = regexp.MustCompile(`^((?:\x1b\[[0-9;:]*m)*) +`)

// sessionBox draws the session inside a border: its name and the first line of its footer, the
// status line of Claude Code, in the top border; the second, its mode line, in the bottom one.
func sessionBox(frame lipgloss.Style, title []cell, footer, lines []string, width int) []string {
	inner := max(10, width-2)
	// a line of the session in a border, cut to room, with its styles closed before the border goes on
	inset := func(text string, room int) (string, int) {
		text = trailing.ReplaceAllString(text, "")
		for loc := leading.FindStringSubmatchIndex(text); loc != nil; loc = leading.FindStringSubmatchIndex(text) {
			text = text[:loc[3]] + text[loc[1]:] // the spaces go, the styles they sit among stay
		}
		if room < 4 || strings.TrimSpace(escapes.ReplaceAllString(text, "")) == "" {
			return "", 0
		}
		text = plain.MaxWidth(room - 2).Render(text)
		return " " + text + "\x1b[0m ", lipgloss.Width(text) + 2
	}
	// The name and the status line, centered in the top border the way boxed centers a title.
	name := render(title)
	group, used := " "+name+" ", lipgloss.Width(name)+2
	if len(footer) > 0 {
		status, w := inset(footer[0], inner-used-3)
		group, used = group+frame.Render("─")+status, used+1+w
	}
	left := max(1, (inner-used)/2)
	out := []string{frame.Render("┌"+strings.Repeat("─", left)) + group +
		frame.Render(strings.Repeat("─", max(0, inner-left-used))+"┐")}
	pad := plain.Width(inner).MaxWidth(inner)
	for _, line := range lines {
		out = append(out, frame.Render("│")+pad.Render(line)+frame.Render("│"))
	}
	foot, used := frame.Render("└─"), 1
	if len(footer) > 1 {
		mode, w := inset(footer[1], inner-used-1)
		foot, used = foot+mode, used+w
	}
	return append(out, foot+frame.Render(strings.Repeat("─", max(0, inner-used))+"┘"))
}

// wayOut is the key that leaves a frame, as its bottom line shows it.
func (m model) wayOut() drawnHint {
	does := "back to the board"
	if m.pluginTab != "" {
		does = "board keys"
	}
	out, _ := m.draw(h(keys.Detach, does), 0, 0)
	return out
}

// jumpHint is a key of a plugin as the bottom line of a frame shows it, and what it does there.
type jumpHint struct {
	plugin     int // its place among the plugins
	key, label string
}

// jumpHints are the keys of the plugins under a frame: each goes to its plugin, and that of the plugin
// entered goes back.
func (m model) jumpHints() []jumpHint {
	var out []jumpHint
	for i, p := range m.plugins {
		if p.Key == "" {
			continue
		}
		label := p.Name
		if p.Name == m.pluginTab && m.view == viewEmbed {
			label = "back"
		}
		out = append(out, jumpHint{i, "<" + p.Key + ">", " " + label})
	}
	return out
}

// embedView draws the header, the session or the plugin in the board's frame, and the bottom line.
// A plugin keeps the tabs of the board between the header and the frame; its border is dim while it
// is only watched.
func (m model) embedView() string {
	_, rows := m.frameSize()
	plugin := m.session.plugin
	screen, footer, _ := split(m.session.lines(), rows, plugin == "")
	var lines []string
	var title []cell
	key := stateStyles["running"]
	border := key
	out := m.wayOut()
	bottom := []cell{c(out.key, key), c(out.does, dim)}
	if plugin != "" {
		if m.view != viewEmbed {
			border = dim
			bottom = nil
			for _, one := range []hint{h(keys.Attach, "enter"), tabsHint} {
				if d, ok := m.draw(one, 0, 0); ok {
					if len(bottom) > 0 {
						bottom = append(bottom, c("  ", dim))
					}
					bottom = append(bottom, c(d.key, key), c(d.does, dim))
				}
			}
		}
		title = []cell{c(plugin, stateStyles["parked"].Bold(true))}
		lines = append(m.header(), plain.MaxWidth(m.width).Render(render(m.tabCells())))
	} else {
		name := m.session.taskID
		if t := m.taskByID(name); t != nil {
			name = t.Short
		}
		title = []cell{c("session", stateStyles["parked"].Bold(true)), c("(", plain), c(name, stateStyles["review"]), c(")", plain)}
		lines = append(m.headerWith(m.sessionFacts()), "")
	}
	for _, h := range m.jumpHints() {
		bottom = append(bottom, c("  "+h.key, stateStyles["running"]), c(h.label, dim))
	}
	lines = append(lines, sessionBox(border, title, footer, screen, m.width)...)
	lines = append(lines, plain.MaxWidth(m.width).Render(m.withMusic(" "+render(bottom))))
	return strings.Join(lines, "\n")
}
