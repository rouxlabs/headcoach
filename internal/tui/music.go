package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/keys"
	"github.com/rouxlabs/headcoach/internal/spotify"
)

const (
	trackPoll = 2 * time.Second        // between two reads of what Spotify plays
	eqStep    = 120 * time.Millisecond // between two frames of the equalizer
	eqBars    = 8
)

// eqLevels are the heights of a bar of the equalizer, from silent to full.
var eqLevels = []rune("▁▂▃▄▅▆▇█")

// player is what the board asks of the music player: the track it plays, and a button to press.
// Nil when the config does not turn the music on.
type player struct {
	now func() (spotify.Track, error)
	do  func(spotify.Action) error
}

// spotifyPlayer asks the Spotify app.
func spotifyPlayer() *player {
	return &player{
		now: func() (spotify.Track, error) { return spotify.Now(context.Background()) },
		do:  func(a spotify.Action) error { return spotify.Do(context.Background(), a) },
	}
}

// music is the state of the now-playing corner of the board.
type music struct {
	track   spotify.Track
	at      time.Time // when track was read: the position moves on from there while it plays
	err     error     // why the last read failed, told when a key of the player is pressed
	bars    [eqBars]int
	targets [eqBars]int
	dancing bool // an eqMsg is on its way
	reading bool // a read of the player is on its way: a slow player gets one at a time
}

type (
	// trackPollMsg asks for the next read of the player.
	trackPollMsg struct{}
	// trackMsg carries what the player plays.
	trackMsg struct {
		track spotify.Track
		err   error
	}
	// eqMsg asks for the next frame of the equalizer.
	eqMsg struct{}
	// pressedMsg says how a button of the player went.
	pressedMsg struct{ err error }
)

func nextTrackPoll() tea.Cmd {
	return tea.Tick(trackPoll, func(time.Time) tea.Msg { return trackPollMsg{} })
}

func nextEq() tea.Cmd { return tea.Tick(eqStep, func(time.Time) tea.Msg { return eqMsg{} }) }

func (m *model) readTrack() tea.Cmd {
	if m.music.reading {
		return nil
	}
	m.music.reading = true
	p := m.player
	return func() tea.Msg {
		track, err := p.now()
		return trackMsg{track, err}
	}
}

func (m model) press(a spotify.Action) tea.Cmd {
	p := m.player
	return func() tea.Msg { return pressedMsg{p.do(a)} }
}

// musicUpdate handles the messages of the player; took is false for any other message.
func (m model) musicUpdate(msg tea.Msg) (_ model, _ tea.Cmd, took bool) {
	switch msg := msg.(type) {
	case trackPollMsg:
		read := m.readTrack()
		return m, tea.Batch(read, nextTrackPoll()), true
	case trackMsg:
		m.music.track, m.music.err, m.music.at = msg.track, msg.err, time.Now()
		m.music.reading = false
		if msg.track.Playing && !m.music.dancing {
			m.music.dancing = true
			return m, nextEq(), true
		}
		return m, nil, true
	case eqMsg:
		if !m.music.track.Playing {
			m.music.dancing = false
			m.music.bars = [eqBars]int{}
			return m, nil, true
		}
		m.music.dance()
		return m, nextEq(), true
	case pressedMsg:
		if msg.err != nil {
			m.say(msg.err.Error(), true)
			return m, nil, true
		}
		read := m.readTrack()
		return m, read, true
	}
	return m, nil, false
}

// musicKey presses the button of the player an action stands for: the previous track, play or pause,
// the next one.
func (m model) musicKey(do keys.Action) (_ model, _ tea.Cmd, took bool) {
	action, ok := map[keys.Action]spotify.Action{keys.PreviousTrack: spotify.Previous, keys.PlayPause: spotify.Toggle, keys.NextTrack: spotify.Next}[do]
	if !ok || m.player == nil {
		return m, nil, false
	}
	if m.music.err != nil {
		m.say("Spotify does not answer: "+m.music.err.Error(), true)
	}
	var cmds []tea.Cmd
	if action == spotify.Toggle && m.music.track.Title != "" {
		// The corner answers at once, not at the next read.
		m.music.track.Position = m.elapsed()
		m.music.at = time.Now()
		m.music.track.Playing = !m.music.track.Playing
		if m.music.track.Playing && !m.music.dancing {
			m.music.dancing = true
			cmds = append(cmds, nextEq())
		}
	}
	return m, tea.Batch(append(cmds, m.press(action))...), true
}

// dance moves each bar of the equalizer one level toward its target, and gives a bar that got there
// a new one. The bass bars on the left jump higher than the treble ones.
func (mu *music) dance() {
	for i := range mu.bars {
		switch {
		case mu.bars[i] < mu.targets[i]:
			mu.bars[i] += 1 + rand.IntN(2)
		case mu.bars[i] > mu.targets[i]:
			mu.bars[i]--
		default:
			top := len(eqLevels) - i/3
			mu.targets[i] = rand.IntN(top)
		}
		mu.bars[i] = max(0, min(len(eqLevels)-1, mu.bars[i]))
	}
}

// equalizer draws the bars.
func (mu music) equalizer() string {
	var out strings.Builder
	for _, level := range mu.bars {
		out.WriteRune(eqLevels[level])
	}
	return out.String()
}

// elapsed is how far into the track the player is now.
func (m model) elapsed() time.Duration {
	pos := m.music.track.Position
	if m.music.track.Playing && !m.music.at.IsZero() {
		pos += time.Since(m.music.at)
	}
	if length := m.music.track.Length; length > 0 {
		pos = min(pos, length)
	}
	return pos
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// clipEnd cuts the end of a text wider than room, and marks the cut.
func clipEnd(text string, room int) string {
	if lipgloss.Width(text) <= room {
		return text
	}
	rest := []rune(text)
	for len(rest) > 0 && lipgloss.Width(string(rest))+1 > room {
		rest = rest[:len(rest)-1]
	}
	return string(rest) + "…"
}

// nowPlaying is the corner of the bottom line that shows the track: its title and artist, the
// equalizer, and the time, in at most room cells. It gives up the time, then cuts the title, to fit;
// nil when nothing plays or nothing fits.
func (m model) nowPlaying(room int) []cell {
	t := m.music.track
	if m.player == nil || t.Title == "" {
		return nil
	}
	icon, bars := c("♪ ", accent), c(m.music.equalizer(), stateStyles["running"])
	if !t.Playing {
		icon, bars = c("❚❚ ", dim), c(strings.Repeat(string(eqLevels[0]), eqBars), dim)
	}
	text := t.Title
	if t.Artist != "" {
		text += " · " + t.Artist
	}
	when := "  " + clock(m.elapsed())
	if t.Length > 0 {
		when += "/" + clock(t.Length)
	}
	const least = 8 // a title cut shorter says nothing
	fixed := lipgloss.Width(icon.text) + 2 + eqBars
	if m.mouseOn {
		fixed += 2 + lipgloss.Width(m.buttons())
	}
	if room-fixed-lipgloss.Width(when) < least {
		when = ""
	}
	space := room - fixed - lipgloss.Width(when)
	if space < least {
		return nil
	}
	text = clipEnd(text, space)
	title, artist := text, ""
	if i := strings.Index(text, " · "); i >= 0 {
		title, artist = text[:i], text[i:]
	}
	out := []cell{icon, c(title, plain), c(artist, dim), c("  ", plain), bars, c(when, dim)}
	if m.mouseOn {
		out = append(out, c("  ", plain), c(m.buttons(), accent))
	}
	return out
}

// buttons are the buttons of the player a click presses, drawn last on the bottom line with the mouse
// on: the previous track, play or pause, the next. Each is 2 cells wide, one cell apart.
func (m model) buttons() string {
	if m.music.track.Playing {
		return "◀◀ ▮▮ ▶▶"
	}
	return "◀◀  ▶ ▶▶"
}

// buttonAt is what the button of the player drawn at a cell does, "" for none: the buttons end the
// bottom line of the screen.
func (m model) buttonAt(x, y int) keys.Action {
	if m.player == nil || !m.mouseOn || m.music.track.Title == "" {
		return ""
	}
	lines := strings.Split(m.View(), "\n")
	if y != len(lines)-1 {
		return ""
	}
	line := strings.TrimRight(escapes.ReplaceAllString(lines[y], ""), " ")
	if !strings.HasSuffix(line, m.buttons()) {
		return "" // no room for the corner
	}
	switch x - (lipgloss.Width(line) - lipgloss.Width(m.buttons())) {
	case 0, 1:
		return keys.PreviousTrack
	case 3, 4:
		return keys.PlayPause
	case 6, 7:
		return keys.NextTrack
	}
	return ""
}

// withMusic puts the corner on the right of a bottom line, when there is room for it.
func (m model) withMusic(line string) string {
	room := m.width - lipgloss.Width(line) - 3
	corner := m.nowPlaying(room)
	if corner == nil {
		return line
	}
	right := render(corner)
	return line + strings.Repeat(" ", max(2, m.width-1-lipgloss.Width(line)-lipgloss.Width(right))) + right
}
