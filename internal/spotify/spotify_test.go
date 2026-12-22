package spotify

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseAppleScript(t *testing.T) {
	got := parse("playing\tSo What\tMiles Davis\t562000\t83\n", time.Millisecond, time.Second)
	want := Track{Title: "So What", Artist: "Miles Davis", Playing: true, Length: 562 * time.Second, Position: 83 * time.Second}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParsePlayerctl(t *testing.T) {
	got := parse("Paused\tBlue in Green\tMiles Davis\t337000000\t1500000\n", time.Microsecond, time.Microsecond)
	want := Track{Title: "Blue in Green", Artist: "Miles Davis", Length: 337 * time.Second, Position: 1500 * time.Millisecond}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseDecimalComma(t *testing.T) {
	if got := parse("playing\tA\tB\t1000\t12,5", time.Millisecond, time.Second); got.Position != 12500*time.Millisecond {
		t.Errorf("position %v, want 12.5s", got.Position)
	}
}

func TestParseNothing(t *testing.T) {
	for _, out := range []string{"", "\n", "playing\t\tB\t1\t1", "garbage"} {
		if got := parse(out, time.Millisecond, time.Second); got != (Track{}) {
			t.Errorf("parse(%q) = %+v, want no track", out, got)
		}
	}
}

// fake replaces the command runner, and records what it was asked to run.
func fake(t *testing.T, out string, err error) *[]string {
	t.Helper()
	var calls []string
	saved := run
	run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return []byte(out), err
	}
	t.Cleanup(func() { run = saved })
	return &calls
}

func TestNow(t *testing.T) {
	line := "playing\tSo What\tMiles Davis\t562000\t83"
	if runtime.GOOS != "darwin" {
		line = "Playing\tSo What\tMiles Davis\t562000000\t83000000"
	}
	fake(t, line, nil)
	got, err := Now(context.Background())
	if err != nil || got.Title != "So What" || !got.Playing || got.Position != 83*time.Second {
		t.Errorf("Now() = %+v, %v", got, err)
	}
}

func TestNowFails(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("playerctl failing means no player")
	}
	fake(t, "", errors.New("not authorized"))
	if _, err := Now(context.Background()); err == nil {
		t.Error("an osascript failure was not reported")
	}
}

func TestDo(t *testing.T) {
	calls := fake(t, "", nil)
	for _, a := range []Action{Previous, Toggle, Next} {
		if err := Do(context.Background(), a); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"previous track", "playpause", "next track"}
	if runtime.GOOS != "darwin" {
		want = []string{"previous", "play-pause", "next"}
	}
	for i, call := range *calls {
		if !strings.HasSuffix(call, want[i]) {
			t.Errorf("call %d = %q, want it to end in %q", i, call, want[i])
		}
	}
}
