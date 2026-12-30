package theme

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestListLeavesBadFilesOut(t *testing.T) {
	dir := write(t, "dusk", "extends = \"nord\"\naccent = 214\nmuted = \"\"\n")
	for name, text := range map[string]string{
		"dawn.toml": "teams = [\"#112233\", 9]", "bad.toml": "accnt = 1", "k9s.toml": "", ".hidden.toml": "accnt = 1", "notes.txt": "hello",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	users, bad := List(dir)
	if len(users) != 2 || users[0].Name != "dawn" || users[1].Name != "dusk" {
		t.Fatalf("themes = %+v", users)
	}
	if len(bad) != 2 || !strings.Contains(bad[0].Error(), "bad.toml: accnt") || !strings.Contains(bad[1].Error(), "k9s is a built-in theme") {
		t.Errorf("bad themes = %v", bad)
	}
	if got := users[1].Colors(); users[1].Extends != "nord" || !reflect.DeepEqual(got, map[string]string{"accent": "#ffaf00"}) || users[1].Teams() != nil {
		t.Errorf("dusk extends %s with %v and the teams %v", users[1].Extends, got, users[1].Teams())
	}
	if got := users[0].Teams(); users[0].Extends != "terminal" || !reflect.DeepEqual(got, []string{"#112233", "#ff0000"}) {
		t.Errorf("dawn extends %s with the teams %v", users[0].Extends, got)
	}
	if users, bad := List(filepath.Join(dir, "none")); len(users)+len(bad) != 0 {
		t.Errorf("no folder: %v, %v", users, bad)
	}
}

func TestHexOf(t *testing.T) {
	for color, want := range map[string]string{
		"#88C0D0": "#88C0D0", "0": "#000000", "15": "#ffffff", "16": "#000000", "45": "#00d7ff", "117": "#87d7ff",
		"214": "#ffaf00", "231": "#ffffff", "232": "#080808", "245": "#8a8a8a", "255": "#eeeeee",
	} {
		if got := hexOf(color); got != want {
			t.Errorf("hexOf(%s) = %s, want %s", color, got, want)
		}
	}
}
