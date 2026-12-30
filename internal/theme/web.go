package theme

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// List reads the theme files of dir, in the order of their names. A bad one is left out, and told.
func List(dir string) ([]User, []error) {
	var users []User
	var bad []error
	entries, _ := os.ReadDir(dir) // most users have no such folder
	for _, entry := range entries {
		name, isTheme := strings.CutSuffix(entry.Name(), ".toml")
		if !isTheme || !fileName(name) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if _, builtin := Builtin[name]; builtin {
			bad = append(bad, builtinName(path, name))
			continue
		}
		user, err := read(path)
		if err != nil {
			bad = append(bad, err)
			continue
		}
		users = append(users, user)
	}
	return users, bad
}

// Colors gives the colors the file sets as hex values, for a browser: the others are those of the theme
// it extends, which the web board has its own shades of. A color set to "" is left out too.
func (u User) Colors() map[string]string {
	colors := map[string]string{}
	for _, r := range roles {
		if c := *r.color(&u.Palette); u.Set[r.key] && c != "" {
			colors[r.key] = hexOf(c)
		}
	}
	return colors
}

// Teams gives the colors of the trees as hex values, nil when the file does not set them.
func (u User) Teams() []string {
	if !u.Set["teams"] {
		return nil
	}
	teams := []string{}
	for _, c := range u.Palette.Teams {
		teams = append(teams, hexOf(c))
	}
	return teams
}

// ansi are xterm's values of the 16 ANSI colors: a browser has no terminal to ask.
var ansi = [16]string{
	"#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
	"#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
}

// hexOf turns a color of a palette into a hex value: 16 to 231 are a cube of 6 levels of red, green and
// blue, 232 to 255 are greys.
func hexOf(color string) string {
	n, err := strconv.Atoi(color)
	switch {
	case err != nil:
		return color
	case n < 16:
		return ansi[n]
	case n >= 232:
		grey := 8 + 10*(n-232)
		return fmt.Sprintf("#%02x%02x%02x", grey, grey, grey)
	}
	level := func(i int) int {
		if i == 0 {
			return 0
		}
		return 55 + 40*i
	}
	n -= 16
	return fmt.Sprintf("#%02x%02x%02x", level(n/36), level(n/6%6), level(n%6))
}
