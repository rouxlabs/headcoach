package tui

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/keys"
	"github.com/rouxlabs/headcoach/internal/tmux"
)

// fakeSession is an embedded session fed by the test in place of a pty: what the test writes to
// screen is what the program prints, keys holds what the program reads.
type fakeSession struct {
	screen *io.PipeWriter
	mu     sync.Mutex
	keys   bytes.Buffer
}

func (f *fakeSession) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys.Write(p)
}

// typed waits for the program to have read want.
func (f *fakeSession) typed(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		got := f.keys.String()
		f.mu.Unlock()
		if got == want {
			f.mu.Lock()
			f.keys.Reset()
			f.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program read %q, want %q", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// print has the program print text, and waits for the frame it asks for.
func (f *fakeSession) print(t *testing.T, s *embedded, text string) {
	t.Helper()
	if _, err := io.WriteString(f.screen, text); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.next()().(embedFrameMsg); !ok {
		t.Fatal("no frame after the program printed")
	}
}

// embeddedModel is a board of width by height showing a fake session.
func embeddedModel(t *testing.T, width, height int) (model, *embedded, *fakeSession) {
	t.Helper()
	m := loaded(t, nil, task("emb00001", "running", 1))
	m = send(t, m, tea.WindowSizeMsg{Width: width, Height: height})
	out, screen := io.Pipe()
	f := &fakeSession{screen: screen}
	cols, rows := m.embedSize()
	s := newEmbedded("emb00001", out, f, cols, rows)
	t.Cleanup(func() { screen.Close(); s.hangUp() })
	m.session, m.view = s, viewEmbed
	return m, s, f
}

// The session is drawn inside the frame, under the header and above the bottom line, with its colors.
func TestEmbedDrawsTheSessionInTheFrame(t *testing.T) {
	// A name of this computer longer than its column would be cut.
	was := localHost
	localHost = func() string { return "dev@laptop" }
	t.Cleanup(func() { localHost = was })
	m, s, f := embeddedModel(t, 120, 24)
	f.print(t, s, "\x1b[31mhello\x1b[0m\r\nworld")
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 24 {
		t.Fatalf("the view has %d lines, want the 24 of the screen", len(lines))
	}
	top, first, second := plainText(lines[frameTop]), plainText(lines[frameTop+1]), plainText(lines[frameTop+2])
	if !strings.HasPrefix(top, "┌") || !strings.Contains(top, "session(emb00001)") {
		t.Errorf("the frame's top is %q", top)
	}
	if !strings.HasPrefix(first, "│hello ") || !strings.HasSuffix(first, "│") || !strings.HasPrefix(second, "│world") {
		t.Errorf("the session's lines are %q and %q", first, second)
	}
	if !strings.Contains(lines[frameTop+1], "\x1b[31m") {
		t.Errorf("the color of the session is lost: %q", lines[frameTop+1])
	}
	if got := plainText(lines[len(lines)-2]); !strings.HasPrefix(got, "└") {
		t.Errorf("the frame does not end above the bottom line: %q", got)
	}
	if bottom := plainText(lines[len(lines)-1]); !strings.Contains(bottom, "<ctrl-]> back to the board") {
		t.Errorf("the bottom line is %q", bottom)
	}
	// The header keeps the board's facts, and shows the session's in place of the board's keys.
	header := plainText(strings.Join(lines[:headerHeight], "\n"))
	if !strings.Contains(header, "Board:") || !strings.Contains(header, "Task:    emb00001  title emb00001") ||
		!strings.Contains(header, "Host:    dev@laptop") || !strings.Contains(header, "Repo:    repo") ||
		strings.Contains(header, "<a>") || strings.Contains(header, "attach") {
		t.Errorf("the header of an embedded session is\n%s", header)
	}
	// The cursor shows where the program left it, after "world".
	if !strings.Contains(lines[frameTop+2], "\x1b[7m") {
		t.Errorf("no cursor on the second line: %q", lines[frameTop+2])
	}
}

// Keys and pastes go to the session, Ctrl-C too; Ctrl-] leaves it for the board.
func TestEmbedForwardsKeys(t *testing.T) {
	m, s, f := embeddedModel(t, 80, 24)
	m = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hi")})
	f.typed(t, "hi")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyCtrlC}, tea.KeyMsg{Type: tea.KeyBackspace})
	f.typed(t, "\r\x03\x7f")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyUp}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true})
	f.typed(t, "\x1b[A\x1bb")
	// The program asks for application cursor keys and bracketed paste: the keys follow.
	f.print(t, s, "\x1b[?1h\x1b[?2004h")
	m = send(t, m, tea.KeyMsg{Type: tea.KeyUp}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\nb"), Paste: true})
	f.typed(t, "\x1bOA\x1b[200~a\nb\x1b[201~")
	if m.view != viewEmbed || m.session != s {
		t.Fatal("a key left the session")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	m = next.(model)
	if m.view != viewBoard || m.session != nil || !s.hungUp.Load() {
		t.Errorf("Ctrl-] did not come back to the board: view %d", m.view)
	}
	f.typed(t, "")
}

// The focus of the terminal reaches a program that asked for it, and only then.
func TestEmbedFocus(t *testing.T) {
	m, s, f := embeddedModel(t, 80, 24)
	m = send(t, m, tea.BlurMsg{}, tea.FocusMsg{}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	f.typed(t, "a")
	f.print(t, s, "\x1b[?1004h")
	m = send(t, m, tea.BlurMsg{})
	f.typed(t, "\x1b[O")
	m = send(t, m, tea.FocusMsg{})
	f.typed(t, "\x1b[I")
	// The board keeps track with no frame too: what shows while the terminal is blurred hears it.
	m.session, m.view = nil, viewBoard
	m = send(t, m, tea.BlurMsg{})
	m.session, m.view = s, viewEmbed
	send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	f.typed(t, "\x1b[O")
}

// A new size of the terminal gives the session the new inside of the frame.
func TestEmbedResize(t *testing.T) {
	m, s, _ := embeddedModel(t, 80, 24)
	if s.emu.Width() != 78 || s.emu.Height() != 24-frameTop-3+footRows {
		t.Fatalf("the session starts at %dx%d", s.emu.Width(), s.emu.Height())
	}
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if s.emu.Width() != 118 || s.emu.Height() != 40-frameTop-3+footRows {
		t.Errorf("the session is %dx%d after a resize to 120x40", s.emu.Width(), s.emu.Height())
	}
	if lines := strings.Split(m.View(), "\n"); len(lines) != 40 {
		t.Errorf("the view has %d lines, want 40", len(lines))
	}
}

// A click inside the frame goes to the session, once it asked for the mouse; one outside does not.
func TestEmbedMouse(t *testing.T) {
	m, s, f := embeddedModel(t, 80, 24)
	m = send(t, m, click(5, frameTop+3))
	f.print(t, s, "\x1b[?1000h\x1b[?1006h")
	m = send(t, m, click(5, frameTop+3), click(0, frameTop+3), click(5, 1))
	f.typed(t, "\x1b[<0;5;3M")
	if m.view != viewEmbed {
		t.Error("a click left the session")
	}
}

// The session ends on its own: the board comes back.
func TestEmbedEnd(t *testing.T) {
	m, s, f := embeddedModel(t, 80, 24)
	f.screen.Close()
	msg := s.next()()
	if _, ok := msg.(embedEndMsg); !ok {
		t.Fatalf("the end of the program gave %T", msg)
	}
	m = send(t, m, msg)
	if m.view != viewBoard || m.session != nil {
		t.Error("the board did not come back when the session left")
	}
}

// With embed = true, a attaches inside the frame; without, it hands over the terminal as before.
func TestEmbedOnlyWhenAsked(t *testing.T) {
	d := newDaemon(t)
	live := task("emb00001", "running", 1)
	live.Tmux, live.Attach = "hc", []string{"tmux", "-S", "/tmp/sock", "attach-session", "-t", "%1"}
	m := loaded(t, d, live)
	if _, ok := m.attach(live, false)().(embedMsg); ok {
		t.Error("embed = false embedded the session")
	}
	m.embed = true
	msg, ok := m.attach(live, false)().(embedMsg)
	if !ok || msg.taskID != live.ID || strings.Join(msg.argv, " ") != strings.Join(live.Attach, " ") {
		t.Errorf("embed = true gave %+v", msg)
	}
	// The hint tmux shows on entry is left out, from a sub-agent's row too: the frame says how to leave.
	hinted := live
	hinted.Attach = tmux.AttachCommand("%1", "/tmp/sock", keys.Map{})
	for _, fromAgent := range []bool{false, true} {
		msg, _ := m.attach(hinted, fromAgent)().(embedMsg)
		if want := tmux.AttachQuiet("%1", "/tmp/sock"); strings.Join(msg.argv, " ") != strings.Join(want, " ") {
			t.Errorf("fromAgent %v: the embedded attach is %q, want %q", fromAgent, msg.argv, want)
		}
	}
	herdr := live
	herdr.Tmux, herdr.Attach = "herdr", []string{"env", "HERDR_SOCKET_PATH=/s", "herdr", "agent", "attach", "p1"}
	if msg, ok := m.attach(herdr, false)().(embedMsg); !ok || msg.argv[2] != "herdr" {
		t.Errorf("a Herdr session gave %+v", msg)
	}
}

func TestEmbedEnv(t *testing.T) {
	env := embedEnv([]string{"HOME=/h", "TERM=xterm-ghostty", "TERM_PROGRAM=ghostty", "COLORTERM=truecolor"})
	if strings.Join(env, " ") != "HOME=/h TERM=xterm-256color COLORTERM=truecolor" {
		t.Errorf("env = %v", env)
	}
}

// plainText is a line of the screen without its escapes.
func plainText(line string) string { return escapes.ReplaceAllString(line, "") }

// Claude Code's lines under its input box go to the header; the frame ends on the box, anchored at the
// bottom. Anything else stays in the frame.
func TestSplitMovesTheFooter(t *testing.T) {
	rule := strings.Repeat("─", 40)
	screen := []string{"a", "b", "c", rule, "❯ hi", rule, "", "\x1b[32mstatus\x1b[0m", "mode"}
	frame, footer, top := split(screen, 5, true)
	if strings.Join(frame, "|") != "b|c|"+rule+"|❯ hi|"+rule || top != 1 {
		t.Errorf("frame = %q, top %d", frame, top)
	}
	if strings.Join(footer, "|") != "\x1b[32mstatus\x1b[0m|mode" {
		t.Errorf("footer = %q", footer)
	}
	// On a short screen the box stays at the bottom of the frame.
	frame, _, top = split(screen[3:], 5, true)
	if strings.Join(frame, "|") != "||"+rule+"|❯ hi|"+rule || top != -2 {
		t.Errorf("short frame = %q, top %d", frame, top)
	}
	// No room in the header: all stays in the frame, the bottom rows first.
	if frame, footer, _ := split(screen, 5, false); footer != nil || frame[4] != "mode" {
		t.Errorf("unmoved frame = %q, footer %q", frame, footer)
	}
	// Too many lines under the box, such as the list of slash commands: they stay in the frame.
	long := append(append([]string{}, screen[:6]...), "/a", "/b", "/c", "/d")
	if _, footer, _ := split(long, 5, true); footer != nil {
		t.Errorf("a long list moved to the header: %q", footer)
	}
	// A screen with little on it starts at the top.
	if frame, footer, top := split([]string{"x", "", "", "", "", "", ""}, 5, true); frame[0] != "x" || footer != nil || top != 0 {
		t.Errorf("a short screen is drawn from %d: %q", top, frame)
	}
}

// The status line of the session shows in the top border, its mode line in the bottom one, and the
// frame ends on the input box.
func TestEmbedFooterInTheBorders(t *testing.T) {
	m, s, f := embeddedModel(t, 140, 24)
	cols, rows := m.embedSize()
	rule := strings.Repeat("─", cols)
	var out strings.Builder
	for i := 0; i < rows-6; i++ {
		out.WriteString("\r\n")
	}
	out.WriteString(rule + "\r\n❯ typed\r\n" + rule + "\r\n\r\n\x1b[32m  ctx 53%\x1b[0m\r\n  auto mode on")
	f.print(t, s, out.String())
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 24 {
		t.Fatalf("the view has %d lines", len(lines))
	}
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 140 {
			t.Errorf("a line is %d wide: %q", w, plainText(line))
		}
	}
	top, bottom := lines[frameTop], lines[len(lines)-2]
	got := plainText(top)
	before, after, _ := strings.Cut(got, " session(emb00001) ─ ctx 53% ")
	if gap := len([]rune(before)) - len([]rune(after)); gap < -1 || gap > 1 || !strings.HasPrefix(got, "┌──") || !strings.HasSuffix(got, "─┐") || lipgloss.Width(top) != 140 {
		t.Errorf("the top border is %q", got)
	}
	if !strings.Contains(top, "\x1b[32mctx 53%") && !strings.Contains(top, "32mctx 53%") {
		t.Errorf("the status line lost its color: %q", top)
	}
	if got := plainText(bottom); !strings.HasPrefix(got, "└─ auto mode on ─") || !strings.HasSuffix(got, "─┘") || lipgloss.Width(bottom) != 140 {
		t.Errorf("the bottom border is %q", got)
	}
	if last := plainText(lines[len(lines)-3]); !strings.HasPrefix(last, "│──") || !strings.Contains(plainText(lines[len(lines)-4]), "❯ typed") {
		t.Errorf("the frame does not end on the input box: %q", last)
	}
	// A click on the input line reaches its row of the session's screen.
	f.print(t, s, "\x1b[?1000h\x1b[?1006h")
	m = send(t, m, click(3, len(lines)-4))
	f.typed(t, "\x1b[<0;3;"+fmt.Sprint(rows-4)+"M") // the input line is the 5th row from the bottom
}

// The end of a read waits when it may be a character that goes on in the next one.
func TestHoldBack(t *testing.T) {
	const family = "\U0001F468\u200d\U0001F469\u200d"
	for _, c := range []struct {
		text string
		want int
	}{
		{"", 0},
		{"prompt$ ", 0},
		{"\x1b[0m", 0},
		{"line\r\n", 0},
		{"caf\u00e9", 2},
		{"a \u4e16", 3},
		{"xa\u0301\u0302", 5},
		{"a\u0301 ", 0},
		{"x " + family, len(family)},
		{"x\U0001F1EB\U0001F1F7", 8},
		{"\U0001F1EB\U0001F1F7\U0001F1E9", 4},
		{"x\U0001F44D\U0001F3FD", 8},
		{"a\xcc", 2},       // a mark not finished, and its letter
		{"ab \xe4\xb8", 3}, // a character not finished, and the one before
		{"\xf0\x9f", 2},    // nothing before
		{strings.Repeat("\u0301", 35), 0},
		{"a" + strings.Repeat("\u0301", 35), 0},
	} {
		if got := holdBack([]byte(c.text)); got != c.want {
			t.Errorf("holdBack(%+q) = %d, want %d", c.text, got, c.want)
		}
	}
}

// pipedSession is an embedded session of its own, fed by what the test writes to the pipe, that
// holds bytes back for wait.
func pipedSession(t *testing.T, wait time.Duration) (*embedded, *io.PipeWriter) {
	t.Helper()
	out, screen := io.Pipe()
	s := blankEmbedded("emb00001", io.Discard, 40, 3)
	s.wait = wait
	s.run(out)
	t.Cleanup(func() { screen.Close(); <-s.done; s.hangUp() })
	return s, screen
}

// printed is the screen after a program printed parts, one read each, and left.
func printed(t *testing.T, parts ...string) string {
	t.Helper()
	s, screen := pipedSession(t, time.Hour)
	for _, part := range parts {
		if _, err := io.WriteString(screen, part); err != nil {
			t.Fatal(err)
		}
	}
	screen.Close()
	<-s.done
	return strings.Join(s.lines(), "\n")
}

// A character of several code points cut between two reads is drawn as one read whole.
func TestEmbedKeepsCharactersWhole(t *testing.T) {
	for name, text := range map[string]string{
		"marks":  "\u00e9\u0301\u0302",
		"heart":  "\u2764\ufe0f",
		"family": "\U0001F468\u200d\U0001F469\u200d\U0001F467",
		"flags":  "\U0001F1EB\U0001F1F7\U0001F1E9\U0001F1EA",
		"skin":   "\U0001F44D\U0001F3FD",
	} {
		text = "> " + text + "|"
		whole := printed(t, text)
		for cut := 1; cut < len(text); cut++ {
			if got := printed(t, text[:cut], text[cut:]); got != whole {
				t.Errorf("%s cut at %d shows %+q, want %+q", name, cut, got, whole)
			}
		}
	}
}

// What is held back shows after the wait, or at once when the program leaves; ASCII never waits.
func TestEmbedShowsWhatItHolds(t *testing.T) {
	shows := func(s *embedded, want string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !strings.Contains(plainText(strings.Join(s.lines(), "\n")), want) {
			select {
			case <-s.dirty:
			case <-deadline:
				t.Fatalf("%q never shows: %q", want, s.lines())
			}
		}
	}
	s, screen := pipedSession(t, holdWait)
	_, _ = io.WriteString(screen, "caf\u00e9")
	shows(s, "caf\u00e9")

	s, screen = pipedSession(t, time.Hour)
	_, _ = io.WriteString(screen, "prompt$ ")
	shows(s, "prompt$")

	if got := plainText(printed(t, "caf\u00e9")); !strings.Contains(got, "caf\u00e9") {
		t.Errorf("after the end of the session the screen is %q", got)
	}
}
