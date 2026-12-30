package tui

import (
	"hash/fnv"

	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/config"
	"github.com/rouxlabs/headcoach/internal/theme"
)

// active is the palette of the current theme, for the few spots that mix their own style.
var active theme.Palette

func init() { applyTheme(theme.Builtin[theme.Names[0]]) }

// setTheme switches every style of the board to the named theme, a built-in one or one of the user's.
func setTheme(name string) error {
	p, err := theme.Find(config.ThemesDir(), name)
	if err != nil {
		return err
	}
	applyTheme(p)
	return nil
}

func applyTheme(p theme.Palette) {
	fg := func(color string) lipgloss.Style {
		style := lipgloss.NewStyle()
		if color != "" {
			style = style.Foreground(lipgloss.Color(color))
		}
		return style
	}
	active = p
	plain = fg(p.Text)
	bold = fg(p.Text).Bold(true)
	dim = fg(p.Muted)
	if p.Muted == "" {
		dim = lipgloss.NewStyle().Faint(true)
	}
	heading = bold
	if p.Heading != "" {
		heading = fg(p.Heading).Bold(true)
	} else if p.Text == "" {
		heading = dim.Bold(true)
	}
	accent = fg(p.Accent).Bold(true)
	linkStyle = fg(p.Accent).Underline(true)
	alarm = fg(p.Alarm).Bold(true)
	stateStyles = map[string]lipgloss.Style{
		"running": fg(p.Running),
		"waiting": dim, // running, but only waiting on its sub-agents: nothing to look at
		"needs":   fg(p.Needs).Bold(true),
		"review":  fg(p.Review),
		"done":    dim, // over: grey wherever it shows, like the rows of done tasks
		"backlog": dim,
		"parked":  fg(p.Parked),
	}
	levelStyles = map[string]lipgloss.Style{
		"empty": dim,
		"ok":    fg(p.Done),
		"warm":  fg(p.Warm),
		"hot":   alarm,
	}
	whoStyles = map[string]lipgloss.Style{
		"you":   accent,
		"agent": fg(p.Done).Bold(true),
		"tool":  dim,
		"from":  fg(p.Needs).Bold(true), // a message another agent sent: never to be read as yours
	}
	box = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(p.Accent)).Padding(0, 1)
	selected = lipgloss.Color(p.Selected)
	glowStyles = [2]lipgloss.Style{fg(p.Done).Bold(true), fg(p.Done)}
	teamStyles = nil
	for _, color := range p.Teams {
		teamStyles = append(teamStyles, fg(color).Bold(true))
	}
}

// teamStyle is the color of the tree under a task: picked from the task at its top, so that a tree
// keeps its color whatever moves around it.
func teamStyle(team string) lipgloss.Style {
	if len(teamStyles) == 0 {
		return accent
	}
	h := fnv.New32a()
	h.Write([]byte(team))
	return teamStyles[h.Sum32()%uint32(len(teamStyles))]
}
