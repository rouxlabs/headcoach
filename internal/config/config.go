// Package config reads the one TOML file of headcoach. Every key is optional.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/rouxlabs/headcoach/internal/keys"
)

// Profile is one way to launch Claude Code, for example one per account.
type Profile struct {
	Name    string
	Command string
}

// Plugin is a tab of the terminal board that runs a command in the board's frame.
type Plugin struct {
	Name    string `toml:"name"`
	Command string `toml:"command"`
	// Status is a command whose first line shows on the tab; empty for none.
	Status string `toml:"status"`
	// Graphics passes the images the command draws with the kitty graphics protocol on to the
	// board's terminal.
	Graphics bool `toml:"graphics"`
	// Enter gives the command the keys as soon as the board lands on its tab.
	Enter bool `toml:"enter"`
	// Key jumps to the plugin and back, f1 to f12 or ctrl- and a letter; empty for none.
	Key string `toml:"key"`
}

// pluginKey tells whether a plugin can have the key: f1 to f12, or ctrl- and a letter, but ctrl-q, which
// quits the board.
func pluginKey(name string) bool {
	k, err := keys.Parse(name)
	last := name[len(name)-1]
	return err == nil && k.Chord() && k != "ctrl-q" && (name[0] == 'f' || last >= 'a' && last <= 'z')
}

// keyNames are the keys of an action in the file: one, or a list of them.
type keyNames []string

func (k *keyNames) UnmarshalTOML(value any) error {
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	*k = keyNames{}
	for _, one := range list {
		name, ok := one.(string)
		if !ok {
			return fmt.Errorf("%v is not a key: write one as \"a\", or several as [\"a\", \"enter\"]", one)
		}
		*k = append(*k, name)
	}
	return nil
}

// Config holds every setting, with its default when the file does not set it.
type Config struct {
	Host string
	Port int
	// DB is the path of the SQLite file. The tmux socket and the session files live next to it.
	DB string
	// Profiles are kept in the order of the file: the first one is the fallback.
	Profiles []Profile
	// Plugins are kept in the order of the file, the order of their tabs.
	Plugins []Plugin
	// RepoRoots are scanned for git repositories offered in "New task".
	RepoRoots []string
	// PrivateTmux runs the sessions the board starts in a tmux server of its own.
	PrivateTmux bool
	// TmuxSession is, without PrivateTmux, the tmux session new windows open in.
	TmuxSession string
	// JiraURL is the base of a Jira issue link. Empty means no links.
	JiraURL string
	// ContextWindow is the size of the model's context window, for the context gauge of a session
	// whose status line has not reported it.
	ContextWindow int
	// AskModel answers questions about a session. Empty means the profile's default model.
	AskModel string
	// PersonaPattern matches the skills that count as the persona a session works as.
	PersonaPattern string
	// TestPattern matches the shell commands that run a repository's tests, for the review queue.
	TestPattern string
	// Theme is the color theme of the terminal board, and the one the web board starts with.
	Theme string
	// Workdir is the folder a bare name given to `hc new --dir` resolves under.
	Workdir string
	// DoneHideAfter is how long a task stays in sight in Done before the board hides it. Zero: never.
	DoneHideAfter time.Duration
	// Mouse lets the terminal board take the mouse: a click on a task id in a task's detail opens it.
	Mouse bool
	// Tracked are the profiles whose tasks should say what drives them: one without shows untracked.
	Tracked []string
	// Spotify shows the track Spotify plays on the terminal board, and lets < = > steer it.
	Spotify bool
	// Embed draws a session the terminal board enters inside its frame, instead of handing it the terminal.
	Embed bool
	// Keys says which keys do what, on the terminal board and to leave a session.
	Keys keys.Map
}

func xdg(env, fallback string) string {
	if dir := os.Getenv(env); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

func dir(env, xdgEnv, fallback string) string {
	if path := os.Getenv(env); path != "" {
		return path
	}
	return filepath.Join(xdg(xdgEnv, fallback), "headcoach")
}

// Path is where the config file lives.
func Path() string {
	if path := os.Getenv("HC_CONFIG"); path != "" {
		return path
	}
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "headcoach", "config.toml")
}

// ThemesDir holds the color themes of the user, a file each, next to the config file.
func ThemesDir() string { return filepath.Join(filepath.Dir(Path()), "themes") }

// StateDir holds the database, the daemon log and the board's tmux socket.
func StateDir() string { return dir("HC_STATE_DIR", "XDG_STATE_HOME", ".local/state") }

// DataDir holds the scripts Claude Code calls.
func DataDir() string { return dir("HC_DATA_DIR", "XDG_DATA_HOME", ".local/share") }

// Default is the configuration of a machine without a config file.
func Default() *Config {
	return &Config{
		Host:           "127.0.0.1",
		Port:           7337,
		DB:             filepath.Join(StateDir(), "board.db"),
		Profiles:       []Profile{{Name: "default", Command: "claude"}},
		PrivateTmux:    true,
		ContextWindow:  200_000,
		AskModel:       "haiku",
		PersonaPattern: "(^|[-_])(developer|reviewer|architect|researcher|planner|tester)($|[-_])",
		TestPattern:    DefaultTestPattern,
		Theme:          "terminal",
		DoneHideAfter:  12 * time.Hour,
	}
}

// DefaultTestPattern matches the usual ways to run a repository's tests.
const DefaultTestPattern = `\b(make (check|test)|go test|cargo test|pytest|tox|(npm|pnpm|yarn|bun) (run )?test|mvn (verify|test)|gradlew? (check|test)|ctest|rspec|phpunit)\b`

// file mirrors the TOML file. Pointers tell a missing key from a zero value.
type file struct {
	Host           *string           `toml:"host"`
	Port           any               `toml:"port"`
	DB             *string           `toml:"db"`
	Profiles       map[string]string `toml:"profiles"`
	Plugins        []Plugin          `toml:"plugins"`
	RepoRoots      []string          `toml:"repo_roots"`
	PrivateTmux    *bool             `toml:"private_tmux"`
	TmuxSession    *string           `toml:"tmux_session"`
	JiraURL        *string           `toml:"jira_url"`
	ContextWindow  any               `toml:"context_window"`
	AskModel       *string           `toml:"ask_model"`
	PersonaPattern *string           `toml:"persona_pattern"`
	TestPattern    *string           `toml:"test_pattern"`
	Theme          *string           `toml:"theme"`
	Workdir        *string           `toml:"workdir"`
	DoneHideAfter  any               `toml:"done_hide_after"`
	Mouse          *bool             `toml:"mouse"`
	Tracked        []string          `toml:"tracked"`
	Spotify        *bool             `toml:"spotify"`
	Embed          *bool             `toml:"embed"`

	Keys map[string]keyNames `toml:"keys"`
}

// Load reads the config file at path, or at Path() when path is empty. A missing file is not an error.
func Load(path string) (*Config, error) {
	if path == "" {
		path = Path()
	}
	cfg := Default()
	var raw file
	meta, err := toml.DecodeFile(path, &raw)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, fmt.Errorf("%s: %w", path, err)
	default:
		set(&cfg.Host, raw.Host)
		if cfg.Port, err = number("port", raw.Port, cfg.Port); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if raw.DB != nil {
			cfg.DB = ExpandUser(*raw.DB)
		}
		if len(raw.Profiles) > 0 {
			cfg.Profiles = nil
			for _, key := range meta.Keys() { // a map has no order, the file has one
				if len(key) == 2 && key[0] == "profiles" {
					cfg.Profiles = append(cfg.Profiles, Profile{Name: key[1], Command: raw.Profiles[key[1]]})
				}
			}
		}
		cfg.Plugins = raw.Plugins
		if err := cfg.checkPlugins(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, root := range raw.RepoRoots {
			cfg.RepoRoots = append(cfg.RepoRoots, ExpandUser(root))
		}
		set(&cfg.PrivateTmux, raw.PrivateTmux)
		set(&cfg.TmuxSession, raw.TmuxSession)
		set(&cfg.JiraURL, raw.JiraURL)
		if cfg.ContextWindow, err = number("context_window", raw.ContextWindow, cfg.ContextWindow); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		set(&cfg.AskModel, raw.AskModel)
		set(&cfg.PersonaPattern, raw.PersonaPattern)
		set(&cfg.TestPattern, raw.TestPattern)
		set(&cfg.Theme, raw.Theme)
		if raw.Workdir != nil {
			cfg.Workdir = ExpandUser(*raw.Workdir)
		}
		if cfg.DoneHideAfter, err = duration("done_hide_after", raw.DoneHideAfter, cfg.DoneHideAfter); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		set(&cfg.Mouse, raw.Mouse)
		cfg.Tracked = raw.Tracked
		set(&cfg.Spotify, raw.Spotify)
		set(&cfg.Embed, raw.Embed)
		if err := cfg.readKeys(raw.Keys); err != nil {
			return nil, fmt.Errorf("%s: %w", path, inFile(path, err))
		}
	}
	if theme := os.Getenv("HC_THEME"); theme != "" {
		cfg.Theme = theme
	}
	if port := os.Getenv("HC_PORT"); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			return nil, fmt.Errorf("HC_PORT is not a number: %q", port)
		}
		cfg.Port = n
	}
	if db := os.Getenv("HC_DB"); db != "" {
		cfg.DB = ExpandUser(db)
	}
	return cfg, nil
}

// readKeys takes the keys of the file. The key of a plugin works in every view: no action can have it.
func (c *Config) readKeys(names map[string]keyNames) error {
	set := make(map[string][]string, len(names))
	for action, ks := range names {
		set[action] = ks
	}
	var err error
	if c.Keys, err = keys.Read(set); err != nil {
		return err
	}
	for _, p := range c.Plugins {
		// An action left on its default keys gives way to the plugin.
		if a := c.Keys.Owner(keys.Key(p.Key)); a != "" {
			return keys.Mistake(a, "%q is the key of both %s and the plugin %q: give one of them another key", p.Key, a, p.Name)
		}
	}
	return nil
}

var (
	tableLine = regexp.MustCompile(`^\s*\[+\s*([^\]]*?)\s*\]+\s*(#.*)?$`)
	keyLine   = regexp.MustCompile(`^\s*([\w\-."' ]+?)\s*=`)
	unquote   = strings.NewReplacer(`"`, "", "'", "", " ", "")
)

// inFile adds to a mistake about the keys the line of the file it is on.
func inFile(path string, err error) error {
	var mistake *keys.Error
	raw, readErr := os.ReadFile(path)
	if !errors.As(err, &mistake) || readErr != nil {
		return err
	}
	table := ""
	for i, line := range strings.Split(string(raw), "\n") {
		if t := tableLine.FindStringSubmatch(line); t != nil {
			table = unquote.Replace(t[1]) + "."
			continue
		}
		k := keyLine.FindStringSubmatch(line)
		if k == nil {
			continue
		}
		if name := table + unquote.Replace(k[1]); name == "keys."+mistake.Action || name == "keys" {
			return fmt.Errorf("line %d: %w", i+1, err)
		}
	}
	return err
}

// checkPlugins refuses a plugin that cannot run, or whose tab would read as another one.
func (c *Config) checkPlugins() error {
	seen, keys := map[string]bool{}, map[string]string{}
	for _, p := range c.Plugins {
		switch {
		case strings.TrimSpace(p.Name) == "":
			return fmt.Errorf("a plugin needs a name")
		case strings.TrimSpace(p.Command) == "":
			return fmt.Errorf("plugin %q needs a command", p.Name)
		case seen[p.Name]:
			return fmt.Errorf("two plugins are named %q", p.Name)
		case p.Name == "All" || c.HasProfile(p.Name):
			return fmt.Errorf("plugin %q has the name of another tab", p.Name)
		case p.Key != "" && !pluginKey(p.Key):
			return fmt.Errorf("plugin %q cannot have the key %q: f1 to f12, or ctrl- and a letter other than c, q, h, i, j and m", p.Name, p.Key)
		case p.Key != "" && keys[p.Key] != "":
			return fmt.Errorf("plugins %q and %q have the same key %q", keys[p.Key], p.Name, p.Key)
		}
		seen[p.Name], keys[p.Key] = true, p.Name
	}
	return nil
}

// number reads a key that may be written as a number or as a quoted number.
func number(key string, value any, fallback int) (int, error) {
	switch v := value.(type) {
	case nil:
		return fallback, nil
	case int64:
		return int(v), nil
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n, nil
		}
	}
	return 0, fmt.Errorf("%s must be a number", key)
}

// duration reads a key written as a duration such as "12h" or "90m", or as 0 for none.
func duration(key string, value any, fallback time.Duration) (time.Duration, error) {
	switch v := value.(type) {
	case nil:
		return fallback, nil
	case int64:
		if v == 0 {
			return 0, nil
		}
	case string:
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil && d >= 0 {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%s must be a duration such as \"12h\", or 0", key)
}

func set[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

// ExpandUser turns a leading ~ into the home directory.
func ExpandUser(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// RealPath resolves symlinks as far as the path exists, like realpath does.
func RealPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(RealPath(parent), filepath.Base(path))
}

// URL is the address of the daemon.
func (c *Config) URL() string { return fmt.Sprintf("http://%s:%d", c.Host, c.Port) }

// TmuxSocket is the socket of the tmux server the board starts sessions in.
// Empty means your own default server.
func (c *Config) TmuxSocket() string {
	if !c.PrivateTmux {
		return ""
	}
	// Resolved, so a state directory reached through a symlink still names one server.
	return RealPath(filepath.Join(filepath.Dir(c.DB), "tmux.sock"))
}

// TmuxConf is the config file of the board's own tmux server.
func (c *Config) TmuxConf() string { return filepath.Join(filepath.Dir(c.DB), "tmux.conf") }

// SessionsDir holds one small file per Claude session id, with the short task id. The status line reads it.
func (c *Config) SessionsDir() string { return filepath.Join(filepath.Dir(c.DB), "sessions") }

// HandoffPath is where a task's handoff file lives, next to the board's database: never in a checkout.
func (c *Config) HandoffPath(taskID string) string {
	return filepath.Join(filepath.Dir(c.DB), "handoff", taskID+".md")
}

// HasProfile tells whether a profile of that name is configured.
func (c *Config) HasProfile(name string) bool {
	for _, p := range c.Profiles {
		if p.Name == name {
			return true
		}
	}
	return false
}

// ProfileNames lists the profiles in the order of the file.
func (c *Config) ProfileNames() []string {
	names := make([]string, 0, len(c.Profiles))
	for _, p := range c.Profiles {
		names = append(names, p.Name)
	}
	return names
}

// FirstProfile is the profile used when none is named.
func (c *Config) FirstProfile() string {
	if len(c.Profiles) == 0 {
		return "default"
	}
	return c.Profiles[0].Name
}

// Launcher is the command that starts Claude Code for a profile.
func (c *Config) Launcher(profile string) string {
	for _, p := range c.Profiles {
		if p.Name == profile && p.Command != "" {
			return p.Command
		}
	}
	if len(c.Profiles) > 0 {
		return c.Profiles[0].Command
	}
	return "claude"
}

// ProfileFor maps a CLAUDE_CONFIG_DIR to a profile name: ~/.claude-team matches the team profile.
func (c *Config) ProfileFor(configDir string) string {
	name := ""
	if configDir != "" {
		name = filepath.Base(configDir)
	}
	for _, p := range c.Profiles {
		if name == p.Name || strings.HasSuffix(name, "-"+p.Name) {
			return p.Name
		}
	}
	if c.HasProfile("default") {
		return "default"
	}
	return c.FirstProfile()
}
