// Package spotify reads the track Spotify plays and steers it, so the terminal board can show it and
// skip it. It asks the Spotify app itself: through AppleScript on macOS, through playerctl elsewhere.
// No account and no token are involved.
package spotify

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Track is what Spotify plays. A zero Track means Spotify is closed or has nothing loaded.
type Track struct {
	Title    string
	Artist   string
	Playing  bool
	Length   time.Duration
	Position time.Duration
}

// Action is a button of the player.
type Action int

const (
	Previous Action = iota
	Toggle          // play or pause
	Next
)

// wait bounds one call to the player: a stuck osascript must not hold the board.
const wait = 3 * time.Second

// run runs a command and returns its output. Tests replace it.
var run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// The AppleScript asks whether Spotify runs before it talks to it: a tell would launch it.
// The position comes as whole seconds, so that a locale with a decimal comma reads the same.
const nowScript = `if application "Spotify" is running then
	tell application "Spotify"
		if current track is missing value then return ""
		set t to current track
		return (player state as string) & tab & (name of t) & tab & (artist of t) & tab & (duration of t) & tab & ((player position) as integer)
	end tell
end if
return ""`

// playerctlFormat prints the same fields as nowScript; the length and the position are in microseconds.
const playerctlFormat = "{{status}}\t{{title}}\t{{artist}}\t{{mpris:length}}\t{{position}}"

// Now returns the track Spotify plays.
func Now(ctx context.Context) (Track, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if runtime.GOOS == "darwin" {
		out, err := run(ctx, "osascript", "-e", nowScript)
		if err != nil {
			return Track{}, fmt.Errorf("osascript: %w", err)
		}
		return parse(string(out), time.Millisecond, time.Second), nil
	}
	out, err := run(ctx, "playerctl", "--player=spotify", "metadata", "--format", playerctlFormat)
	if err != nil {
		// playerctl fails when no player runs: Spotify is closed, which is no error.
		if _, missing := exec.LookPath("playerctl"); missing != nil {
			return Track{}, fmt.Errorf("playerctl is not installed: %w", missing)
		}
		return Track{}, nil
	}
	return parse(string(out), time.Microsecond, time.Microsecond), nil
}

// Do presses a button of the player.
func Do(ctx context.Context, a Action) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var err error
	if runtime.GOOS == "darwin" {
		verb := [...]string{Previous: "previous track", Toggle: "playpause", Next: "next track"}[a]
		_, err = run(ctx, "osascript", "-e", `if application "Spotify" is running then tell application "Spotify" to `+verb)
	} else {
		verb := [...]string{Previous: "previous", Toggle: "play-pause", Next: "next"}[a]
		_, err = run(ctx, "playerctl", "--player=spotify", verb)
	}
	if err != nil {
		return fmt.Errorf("spotify: %w", err)
	}
	return nil
}

// parse reads one line of tab-separated fields: the state, the title, the artist, the length and
// the position, each number in its unit. A line it cannot read is no track.
func parse(out string, lengthUnit, positionUnit time.Duration) Track {
	fields := strings.Split(strings.TrimRight(out, "\r\n"), "\t")
	if len(fields) != 5 || fields[1] == "" {
		return Track{}
	}
	number := func(s string, unit time.Duration) time.Duration {
		n, _ := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
		return time.Duration(n * float64(unit))
	}
	return Track{
		Title:    fields[1],
		Artist:   fields[2],
		Playing:  strings.EqualFold(fields[0], "playing"),
		Length:   number(fields[3], lengthUnit),
		Position: number(fields[4], positionUnit),
	}
}
