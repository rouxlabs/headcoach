package theme

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// write puts a theme file in a folder of its own and returns the folder.
func write(t *testing.T, name, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFindABuiltinTheme(t *testing.T) {
	if len(Names) != len(Builtin) {
		t.Errorf("Names lists %d themes, Builtin has %d", len(Names), len(Builtin))
	}
	for _, name := range Names {
		if p, err := Find(t.TempDir(), name); err != nil || !reflect.DeepEqual(p, Builtin[name]) {
			t.Errorf("Find(%q) = %v, %v", name, p, err)
		}
	}
	if p, err := Find(t.TempDir(), ""); err != nil || !reflect.DeepEqual(p, Builtin["terminal"]) {
		t.Errorf("no name should be the default theme: %v, %v", p, err)
	}
}

func TestAThemeFileExtendsABuiltinTheme(t *testing.T) {
	dir := write(t, "dusk", "extends = \"nord\"\naccent = \"#ff8800\"\nneeds = 214\ndone = \"42\"\ntext = \"\"\nteams = [\"#112233\", 5]\n")
	want := Builtin["nord"]
	want.Accent, want.Needs, want.Done, want.Text, want.Teams = "#ff8800", "214", "42", "", []string{"#112233", "5"}
	if p, err := Find(dir, "dusk"); err != nil || !reflect.DeepEqual(p, want) {
		t.Errorf("dusk = %+v, %v\nwant %+v", p, err, want)
	}
	if Builtin["nord"].Teams[0] != "#88C0D0" {
		t.Error("a theme file changed the built-in theme it extends")
	}
}

func TestAThemeFileFallsBackOnTerminal(t *testing.T) {
	want := Builtin["terminal"]
	want.Selected = "#202020"
	if p, err := Find(write(t, "dusk", `selected = "#202020"`), "dusk"); err != nil || !reflect.DeepEqual(p, want) {
		t.Errorf("dusk = %+v, %v\nwant %+v", p, err, want)
	}
}

func TestABadThemeFileSaysWhereAndWhy(t *testing.T) {
	for text, want := range map[string][]string{
		"accnt = \"#ff8800\"":          {"accnt: unknown role", "accent", "teams"},
		"accent = \"#f80\"":            {"accent: \"#f80\" is not a color", "#RRGGBB"},
		"accent = \"orange\"":          {"accent: \"orange\" is not a color"},
		"accent = \"\"":                {"accent: \"\" is not a color"},
		"accent = 256":                 {"accent: 256 is not a color"},
		"accent = \"-1\"":              {"accent: \"-1\" is not a color"},
		"teams = \"#ff8800\"":          {"teams: must be a list"},
		"teams = [\"1\", \"pink\"]":    {"teams: \"pink\" is not a color"},
		"extends = \"plasma\"":         {"extends: unknown theme \"plasma\"", "terminal, bright, nord, k9s"},
		"extends = 3":                  {"extends: unknown theme 3"},
		"[colors]\ntext = \"1\"":       {"colors: unknown role"},
		"accent = ":                    {"line 1"},
		"text = \"x\"\naccent = \"y\"": {"text: \"x\""}, // the first mistake of the file
	} {
		dir := write(t, "dusk", text)
		_, err := Find(dir, "dusk")
		if err == nil {
			t.Errorf("%q is accepted", text)
			continue
		}
		for _, piece := range append(want, filepath.Join(dir, "dusk.toml")) {
			if !strings.Contains(err.Error(), piece) {
				t.Errorf("%q: %v\nwant %q in it", text, err, piece)
			}
		}
	}
}

func TestAThemeFileCannotTakeABuiltinName(t *testing.T) {
	dir := write(t, "nord", `accent = "#ff8800"`)
	if _, err := Find(dir, "nord"); err == nil || !strings.Contains(err.Error(), "nord is a built-in theme") {
		t.Errorf("a file named as a built-in theme: %v", err)
	}
	if _, err := Find(dir, "k9s"); err != nil {
		t.Errorf("another theme should still work: %v", err)
	}
}

func TestAnUnknownThemeSaysWhereToPutIt(t *testing.T) {
	dir := write(t, "dusk", "")
	for _, name := range []string{"plasma", "../dusk", filepath.Join(dir, "dusk"), ".dusk"} {
		if _, err := Find(filepath.Join(dir, "x"), name); err == nil || !strings.Contains(err.Error(), "unknown theme") {
			t.Errorf("Find(%q): %v", name, err)
		}
	}
	if _, err := Find(dir, "plasma"); err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "<name>.toml")) {
		t.Errorf("an unknown theme does not say where themes go: %v", err)
	}
}

func TestADumpReadsBackAsTheSameTheme(t *testing.T) {
	for _, name := range Names {
		dir := write(t, "copy", Dump(Builtin[name]))
		if p, err := Find(dir, "copy"); err != nil || !reflect.DeepEqual(p, Builtin[name]) {
			t.Errorf("the dump of %s reads back as %+v, %v", name, p, err)
		}
	}
}

// A role added to Palette needs a key in the files, or a dump would lose it.
func TestEveryColorHasAKey(t *testing.T) {
	if n := reflect.TypeFor[Palette]().NumField(); n != len(roles)+1 {
		t.Errorf("Palette has %d colors, a theme file %d keys", n, len(roles)+1)
	}
}
