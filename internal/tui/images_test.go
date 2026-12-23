package tui

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// outer is a terminal that keeps what is written to it.
type outer struct {
	mu  sync.Mutex
	got strings.Builder
}

func (o *outer) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.got.Write(p)
}
func (o *outer) Read([]byte) (int, error) { return 0, nil }
func (o *outer) Close() error             { return nil }
func (o *outer) Fd() uintptr              { return 0 }

func (o *outer) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.got.String()
}

// until waits for ok.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("waited in vain for " + what)
		}
	}
}

// drawing is a board that entered nothing yet on the tab of a plugin running command, and the
// terminal of the board.
func drawing(t *testing.T, command string, graphics, inTmux bool) (model, *outer) {
	t.Helper()
	t.Setenv("HC_GRAPHICS", "")
	t.Setenv("KITTY_WINDOW_ID", "7")
	o := &outer{}
	m := plugged(t, command)
	m.plugins[0].Graphics = graphics
	m.term = &terminal{file: o, tmux: inTmux}
	m, _ = press(t, m, "]")
	return m, o
}

func shows(m model, text string) func() bool {
	return func() bool { return strings.Contains(plainText(strings.Join(m.session.lines(), "\n")), text) }
}

const image = "\x1b_Ga=T,U=1,q=2,i=1;AAAA\x1b\\"

// printImage prints image, then the two variables a program could believe it may draw from.
const printImage = `printf '\033_Ga=T,U=1,q=2,i=1;AAAA\033\\'; echo "g=$HC_GRAPHICS k=$KITTY_WINDOW_ID."; exec sleep 30`

func TestPluginImages(t *testing.T) {
	for _, tc := range []struct {
		name             string
		graphics, inTmux bool
		env, written     string
	}{
		{"with the key", true, false, "g=kitty k=.", image},
		{"in tmux", true, true, "g=kitty k=.", "\x1bPtmux;\x1b\x1b_Ga=T,U=1,q=2,i=1;AAAA\x1b\x1b\\\x1b\\"},
		{"without the key", false, false, "g= k=.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, o := drawing(t, printImage, tc.graphics, tc.inTmux)
			until(t, "the text", shows(m, tc.env))
			// What a program prints before a text is out before the frame that shows the text.
			if got := o.String(); got != tc.written {
				t.Errorf("the terminal got %q, want %q", got, tc.written)
			}
		})
	}
}

// A sequence the program wrapped for tmux itself reaches the terminal as a bare one does.
func TestPluginImagesWrappedByTheProgram(t *testing.T) {
	m, o := drawing(t, `printf '\033Ptmux;\033\033_Ga=T,U=1,q=2,i=1;AAAA\033\033\\\033\\'; echo end; exec sleep 30`, true, false)
	until(t, "the text", shows(m, "end"))
	if got := o.String(); got != image {
		t.Errorf("the terminal got %q, want %q", got, image)
	}
}

func TestPluginImagesInTheBackground(t *testing.T) {
	m, o := drawing(t, "sleep 0.2; "+printImage, true, false)
	if m, _ = press(t, m, "["); m.session != nil {
		t.Fatal("the board is still on the plugin's tab")
	}
	until(t, "the image", func() bool { return o.String() == image })
}

func TestImagesWaitForTheTerminal(t *testing.T) {
	o := &outer{}
	term := &terminal{file: o}
	term.handOver()
	term.pass("one ")
	term.pass("two")
	if got := o.String(); got != "" {
		t.Errorf("written while the terminal was away: %q", got)
	}
	term.takeBack()
	term.pass(" three")
	if got := o.String(); got != "one two three" {
		t.Errorf("the terminal got %q", got)
	}
	var none *terminal // a board that passes no images on
	none.handOver()
	none.takeBack()
}

func TestPassableImages(t *testing.T) {
	for _, data := range []string{"Ga=T,U=1,q=2,i=1;AAAA", "Gq=2,m=0;AA==", "Gm=0,q=2;AA==", "Ga=t,q=2,i=1;AAAA",
		"Ga=p,U=1,q=2,i=1", "Ga=d,q=2", "Ga=d,d=I,i=1,q=2", "Gt=d,q=2;AAAA"} {
		if !passable([]byte(data)) {
			t.Errorf("%q is dropped", data)
		}
	}
	for _, data := range []string{
		"", "Xq=2;AAAA", "Ga=T,i=1;AAAA", "Gq=1;AAAA",
		"Ga=T,q=2,i=1;AAAA", "Ga=p,q=2,i=1", "Ga=T,U=0,q=2;AAAA", "Gq=2,q=0;AAAA", "Gm=0;q=2",
		"Gq=2,t=f;L2V0Yy9wYXNzd2Q=", "Gq=2,t=t;AAAA", "Gq=2,t=s;AAAA", "Gq=2,t=d,t=f;AAAA",
		"Gq=2;AA\nAA", "Gq=2;AA\x07", "Gq=2;é",
	} {
		if passable([]byte(data)) {
			t.Errorf("%q is passed on", data)
		}
	}
}

// Nothing in a frame's environment says which terminal the board runs in.
func TestEmbedEnvHidesTheTerminal(t *testing.T) {
	got := embedEnv([]string{"HOME=/h", "TERM=xterm-kitty", "TERM_PROGRAM=ghostty", "KITTY_WINDOW_ID=1",
		"KITTY_PID=2", "GHOSTTY_BIN_DIR=/g", "HC_GRAPHICS=kitty", "KITTY_CONFIG_DIRECTORY=/k"})
	want := []string{"HOME=/h", "KITTY_CONFIG_DIRECTORY=/k", "TERM=xterm-256color", "COLORTERM=truecolor"}
	if !slices.Equal(got, want) {
		t.Errorf("the environment is %q, want %q", got, want)
	}
}
