// Package theme holds the color themes of the boards: the built-in ones, and those a user keeps in files.
package theme

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Palette is the set of colors of one theme. A color is an ANSI number, a 256-color number or a hex
// value; the terminal board degrades it to what the terminal can show. Empty text keeps the terminal's
// default; empty muted means faint.
type Palette struct {
	Text, Muted, Accent, Alarm           string
	Running, Needs, Review, Done, Parked string
	Warm, Selected                       string
	// Heading colours the table headings; empty falls back on the text color, or dim without one.
	Heading string
	// CursorText recolours the text on the cursor bar; a light bar needs a dark one.
	CursorText string
	// Teams are the colors of the trees of tasks that drive others: each tree takes one.
	Teams []string
}

// Names lists the built-in themes, the default first.
var Names = []string{"terminal", "bright", "nord", "k9s"}

// Builtin holds the built-in themes.
var Builtin = map[string]Palette{
	// terminal takes whatever your terminal theme gives the 16 ANSI colors.
	"terminal": {
		Accent: "6", Alarm: "1",
		Running: "4", Needs: "3", Review: "5", Done: "2", Parked: "6",
		Warm: "3", Selected: "237", Teams: []string{"14", "13", "10", "12", "11"},
	},
	// bright does not depend on the terminal theme: vivid colors and a blue cursor bar.
	"bright": {
		Text: "252", Muted: "245", Accent: "81", Alarm: "203",
		Running: "75", Needs: "215", Review: "204", Done: "113", Parked: "80",
		Warm: "221", Selected: "25", Teams: []string{"81", "213", "120", "111", "222", "177"},
	},
	// nord is the muted blue palette of nordtheme.com.
	"nord": {
		Text: "#D8DEE9", Muted: "#616E88", Accent: "#88C0D0", Alarm: "#BF616A",
		Running: "#81A1C1", Needs: "#EBCB8B", Review: "#B48EAD", Done: "#A3BE8C", Parked: "#8FBCBB",
		Warm: "#EBCB8B", Selected: "#434C5E", Teams: []string{"#88C0D0", "#B48EAD", "#A3BE8C", "#81A1C1", "#D08770", "#EBCB8B"},
	},
	// k9s copies the default k9s skin: orange labels, cyan rows, a light blue cursor bar.
	"k9s": {
		Text: "45", Muted: "245", Accent: "214", Alarm: "196", Heading: "255", CursorText: "16",
		Running: "39", Needs: "214", Review: "201", Done: "42", Parked: "51",
		Warm: "220", Selected: "117", Teams: []string{"51", "207", "118", "75", "220", "171"},
	},
}

// role is a color of a palette as a theme file names it.
type role struct {
	key   string
	color func(*Palette) *string
	empty bool // "" has a meaning of its own
}

// roles are the keys of a theme file with one color, in the order the README lists them. teams, a list,
// comes after them.
var roles = []role{
	{"text", func(p *Palette) *string { return &p.Text }, true},
	{"muted", func(p *Palette) *string { return &p.Muted }, true},
	{"heading", func(p *Palette) *string { return &p.Heading }, true},
	{"accent", func(p *Palette) *string { return &p.Accent }, false},
	{"alarm", func(p *Palette) *string { return &p.Alarm }, false},
	{"warm", func(p *Palette) *string { return &p.Warm }, false},
	{"running", func(p *Palette) *string { return &p.Running }, false},
	{"needs", func(p *Palette) *string { return &p.Needs }, false},
	{"review", func(p *Palette) *string { return &p.Review }, false},
	{"done", func(p *Palette) *string { return &p.Done }, false},
	{"parked", func(p *Palette) *string { return &p.Parked }, false},
	{"selected", func(p *Palette) *string { return &p.Selected }, false},
	{"cursor_text", func(p *Palette) *string { return &p.CursorText }, true},
}

// User is a theme a user keeps in a file.
type User struct {
	Name string
	// Extends is the built-in theme it starts from.
	Extends string
	// Palette has every role, those the file leaves out taken from Extends.
	Palette Palette
	// Set holds the keys of the roles the file sets.
	Set map[string]bool
}

// Find returns the built-in theme of that name, or the one its file in dir describes. No name is the
// default theme.
func Find(dir, name string) (Palette, error) {
	if name == "" {
		name = Names[0]
	}
	path := filepath.Join(dir, name+".toml")
	if p, builtin := Builtin[name]; builtin {
		if _, err := os.Stat(path); err == nil {
			return Palette{}, builtinName(path, name)
		}
		return p, nil
	}
	if fileName(name) {
		user, err := read(path)
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			return user.Palette, err
		}
	}
	return Palette{}, fmt.Errorf("unknown theme %q. Known: %s, or one of your own in %s", name,
		strings.Join(Names, ", "), filepath.Join(dir, "<name>.toml"))
}

// builtinName refuses a file whose theme could not be told from a built-in one.
func builtinName(path, name string) error {
	return fmt.Errorf("%s: %s is a built-in theme, give the file another name", path, name)
}

// fileName tells whether a theme of that name can have a file: no path, no hidden file.
func fileName(name string) bool {
	return name != "" && name[0] != '.' && !strings.ContainsAny(name, `/\`)
}

// read reads one theme file.
func read(path string) (User, error) {
	user := User{Name: strings.TrimSuffix(filepath.Base(path), ".toml"), Extends: Names[0], Set: map[string]bool{}}
	var raw map[string]any
	meta, err := toml.DecodeFile(path, &raw)
	if err != nil {
		return User{}, fmt.Errorf("%s: %w", path, err)
	}
	if value, set := raw["extends"]; set {
		name, _ := value.(string)
		if _, known := Builtin[name]; !known {
			return User{}, fmt.Errorf("%s: extends: unknown theme %#v. A theme extends a built-in one: %s", path, value, strings.Join(Names, ", "))
		}
		user.Extends = name
	}
	user.Palette = Builtin[user.Extends]
	for _, key := range meta.Keys() { // a map has no order, the file has one: its first mistake is told
		name := key.String()
		if name == "extends" {
			continue
		}
		if err := user.Palette.set(name, raw[key[0]]); err != nil {
			return User{}, fmt.Errorf("%s: %s: %w", path, name, err)
		}
		user.Set[name] = true
	}
	return user, nil
}

// set gives the role a file names its value there.
func (p *Palette) set(key string, value any) error {
	if key == "teams" {
		list, ok := value.([]any)
		if !ok {
			return errors.New(`must be a list of colors, such as ["#88C0D0", "213"]`)
		}
		p.Teams = []string{} // a new list: the one here is the built-in theme's
		for _, item := range list {
			c, err := color(item)
			if err != nil {
				return err
			}
			p.Teams = append(p.Teams, c)
		}
		return nil
	}
	var known []string
	for _, r := range roles {
		if r.key == key {
			if value == "" && r.empty {
				*r.color(p) = ""
				return nil
			}
			c, err := color(value)
			if err != nil {
				return err
			}
			*r.color(p) = c
			return nil
		}
		known = append(known, r.key)
	}
	return fmt.Errorf("unknown role. Known: %s, teams", strings.Join(known, ", "))
}

var hex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// color reads a color of a theme file: a hex value, or a number, quoted or not.
func color(value any) (string, error) {
	switch v := value.(type) {
	case int64:
		if v >= 0 && v <= 255 {
			return strconv.FormatInt(v, 10), nil
		}
	case string:
		if hex.MatchString(v) {
			return v, nil
		}
		if n, err := strconv.ParseUint(v, 10, 8); err == nil {
			return strconv.FormatUint(n, 10), nil
		}
	}
	return "", fmt.Errorf("%#v is not a color: \"#RRGGBB\", or a number from 0 to 255", value)
}

// Dump writes a palette as a theme file, every role in it.
func Dump(p Palette) string {
	var b strings.Builder
	for _, r := range roles {
		fmt.Fprintf(&b, "%-11s = %q\n", r.key, *r.color(&p))
	}
	teams := make([]string, len(p.Teams))
	for i, c := range p.Teams {
		teams[i] = strconv.Quote(c)
	}
	fmt.Fprintf(&b, "%-11s = [%s]\n", "teams", strings.Join(teams, ", "))
	return b.String()
}
