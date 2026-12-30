package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/client"
	"github.com/rouxlabs/headcoach/internal/keys"
	"github.com/rouxlabs/headcoach/internal/spotify"
)

// musicModel is a board with a fake player, which records the buttons pressed.
func musicModel(t *testing.T, track spotify.Track) (model, *[]spotify.Action) {
	t.Helper()
	var pressed []spotify.Action
	m := newModel(client.New("http://127.0.0.1:1"))
	m.player = &player{
		now: func() (spotify.Track, error) { return track, nil },
		do:  func(a spotify.Action) error { pressed = append(pressed, a); return nil },
	}
	m.music.track, m.music.at = track, time.Now()
	return m, &pressed
}

var song = spotify.Track{Title: "So What", Artist: "Miles Davis", Playing: true, Length: 562 * time.Second, Position: 83 * time.Second}

func TestNowPlayingShowsTheTrack(t *testing.T) {
	m, _ := musicModel(t, song)
	got := render(m.nowPlaying(80))
	for _, want := range []string{"♪", "So What", "Miles Davis", "1:23/9:22"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q misses %q", got, want)
		}
	}
}

func TestNowPlayingPaused(t *testing.T) {
	paused := song
	paused.Playing = false
	m, _ := musicModel(t, paused)
	got := render(m.nowPlaying(80))
	if !strings.Contains(got, "❚❚") || !strings.Contains(got, strings.Repeat("▁", eqBars)) {
		t.Errorf("a paused track shows %q", got)
	}
}

func TestNowPlayingFits(t *testing.T) {
	m, _ := musicModel(t, song)
	for _, room := range []int{60, 30, 24, 20} {
		if w := lipgloss.Width(render(m.nowPlaying(room))); w > room {
			t.Errorf("room %d: the corner takes %d cells", room, w)
		}
	}
	if got := render(m.nowPlaying(24)); strings.Contains(got, "1:23") {
		t.Errorf("a narrow corner kept the time: %q", got)
	}
	if got := m.nowPlaying(12); got != nil {
		t.Errorf("no room left, the corner still shows %q", render(got))
	}
}

func TestNowPlayingHidden(t *testing.T) {
	m, _ := musicModel(t, spotify.Track{})
	if got := m.nowPlaying(80); got != nil {
		t.Errorf("Spotify plays nothing, the corner shows %q", render(got))
	}
	m.player = nil
	m.music.track = song
	if got := m.withMusic(" tokens"); got != " tokens" {
		t.Errorf("music off, the bottom line is %q", got)
	}
}

func TestWithMusicRightAligned(t *testing.T) {
	m, _ := musicModel(t, song)
	m.width = 120
	got := m.withMusic(" tokens in 1k")
	if w := lipgloss.Width(got); w != m.width-1 {
		t.Errorf("the bottom line is %d cells wide, want %d", w, m.width-1)
	}
}

func TestEqualizerDancesWhilePlaying(t *testing.T) {
	m, _ := musicModel(t, spotify.Track{})
	next, cmd, _ := m.musicUpdate(trackMsg{track: song})
	if cmd == nil || !next.music.dancing {
		t.Fatal("a playing track did not start the equalizer")
	}
	moved := false
	for range 20 {
		next, _, _ = next.musicUpdate(eqMsg{})
		if next.music.bars != [eqBars]int{} {
			moved = true
		}
	}
	if !moved {
		t.Error("the equalizer never moved")
	}
	paused := song
	paused.Playing = false
	next, _, _ = next.musicUpdate(trackMsg{track: paused})
	next, cmd, _ = next.musicUpdate(eqMsg{})
	if cmd != nil || next.music.dancing || next.music.bars != [eqBars]int{} {
		t.Error("a paused track left the equalizer moving")
	}
}

func TestMusicKeys(t *testing.T) {
	m, pressed := musicModel(t, song)
	for _, key := range []string{"<", "=", ">"} {
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		m = next.(model)
		if cmd == nil {
			t.Fatalf("%s pressed nothing", key)
		}
		for _, msg := range drain(cmd) {
			if p, ok := msg.(pressedMsg); ok && p.err != nil {
				t.Fatal(p.err)
			}
		}
	}
	want := []spotify.Action{spotify.Previous, spotify.Toggle, spotify.Next}
	if len(*pressed) != 3 || (*pressed)[0] != want[0] || (*pressed)[1] != want[1] || (*pressed)[2] != want[2] {
		t.Errorf("pressed %v, want %v", *pressed, want)
	}
	if m.music.track.Playing {
		t.Error("= did not pause the corner at once")
	}
}

func TestMusicKeysOff(t *testing.T) {
	m, _ := musicModel(t, song)
	m.player = nil
	if _, _, took := m.musicKey(keys.PlayPause); took {
		t.Error("= steers a player the config did not turn on")
	}
}

func TestMusicKeyTellsWhySpotifyIsSilent(t *testing.T) {
	m, _ := musicModel(t, spotify.Track{})
	m.music.err = errors.New("not authorized")
	m, _, _ = m.musicKey(keys.NextTrack)
	if !strings.Contains(m.notice, "not authorized") {
		t.Errorf("notice %q", m.notice)
	}
}

// drain runs a command and the batches it returns, but not the ticks, which would wait.
func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if batch, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range batch {
				out = append(out, drain(c)...)
			}
			return out
		}
		return []tea.Msg{msg}
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

func TestOneReadAtATime(t *testing.T) {
	m, _ := musicModel(t, song)
	m, first, _ := m.musicUpdate(trackPollMsg{})
	m, _, _ = m.musicUpdate(trackPollMsg{})
	if !m.music.reading || first == nil {
		t.Fatal("a poll did not read the player")
	}
	if read := m.readTrack(); read != nil {
		t.Error("a second read started while the first was on its way")
	}
	m, _, _ = m.musicUpdate(trackMsg{track: song})
	if m.music.reading {
		t.Error("the answer did not end the read")
	}
}

// With the mouse on, the bottom line ends with the buttons of the player, and a click on one presses it.
func TestAClickPressesAButtonOfThePlayer(t *testing.T) {
	m, pressed := musicModel(t, song)
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 20}, boardMsg{})
	last := strings.Count(m.View(), "\n")
	if got := screenAt(m, last, 0, 200); strings.Contains(got, "◀◀") {
		t.Errorf("the buttons show without the mouse: %q", got)
	}
	if m.buttonAt(116, last) != "" {
		t.Error("a click presses a button the mouse does not show")
	}
	m.mouseOn = true
	line := []rune(strings.TrimRight(screenAt(m, last, 0, 200), " "))
	if !strings.HasSuffix(string(line), "◀◀ ▮▮ ▶▶") {
		t.Fatalf("the bottom line does not end with the buttons: %q", string(line))
	}
	from := len(line) - 8
	for _, miss := range []tea.MouseMsg{click(from-1, last), click(from+2, last), click(from, last-1),
		{X: from, Y: last, Action: tea.MouseActionPress, Button: tea.MouseButtonRight}} {
		send(t, m, miss)
	}
	if len(*pressed) != 0 {
		t.Fatalf("a click beside the buttons pressed %v", *pressed)
	}
	for _, x := range []int{from, from + 4, from + 7} {
		next, cmd := m.Update(click(x, last))
		m = next.(model)
		if cmd == nil {
			t.Fatalf("a click at %d pressed nothing", x)
		}
		drain(cmd)
	}
	if want := []spotify.Action{spotify.Previous, spotify.Toggle, spotify.Next}; !slices.Equal(*pressed, want) {
		t.Errorf("the clicks pressed %v, want %v", *pressed, want)
	}
	if m.music.track.Playing || !strings.HasSuffix(strings.TrimRight(screenAt(m, last, 0, 200), " "), "◀◀  ▶ ▶▶") {
		t.Errorf("a paused track shows %q", screenAt(m, last, 0, 200))
	}
}
