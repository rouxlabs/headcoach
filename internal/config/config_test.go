package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/keys"
)

// isolate points every default path into a temporary directory.
func isolate(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HC_STATE_DIR", filepath.Join(tmp, "default-state"))
	t.Setenv("HC_DATA_DIR", filepath.Join(tmp, "default-data"))
	t.Setenv("HC_CONFIG", filepath.Join(tmp, "no-such-config.toml"))
	t.Setenv("HC_PORT", "")
	t.Setenv("HC_DB", "")
	return tmp
}

// A test that sets none of them still lands nowhere near the real board.
func TestTestsKeepOffTheRealBoard(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, path := range []string{StateDir(), DataDir(), Path(), Default().DB, os.Getenv("CLAUDE_CONFIG_DIR")} {
		if !strings.Contains(path, "hc-test-") || strings.HasPrefix(path, home+string(filepath.Separator)) {
			t.Errorf("a test would use %s", path)
		}
	}
	if url := os.Getenv("HC_URL"); url != "http://127.0.0.1:9" {
		t.Errorf("HC_URL = %s", url)
	}
	if dir := os.Getenv("GIT_DIR"); dir != "" {
		t.Errorf("GIT_DIR = %s", dir)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) *Config {
	t.Helper()
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestDefaultsWhenTheFileIsMissing(t *testing.T) {
	tmp := isolate(t)
	cfg := load(t, filepath.Join(tmp, "missing.toml"))
	if cfg.Host != "127.0.0.1" || cfg.Port != 7337 || cfg.URL() != "http://127.0.0.1:7337" {
		t.Errorf("address = %s %d %s", cfg.Host, cfg.Port, cfg.URL())
	}
	if !reflect.DeepEqual(cfg.Profiles, []Profile{{"default", "claude"}}) {
		t.Errorf("profiles = %v", cfg.Profiles)
	}
	if len(cfg.RepoRoots) != 0 || cfg.TmuxSession != "" || !cfg.PrivateTmux || cfg.Mouse || cfg.Embed || len(cfg.Tracked) != 0 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if want := filepath.Join(tmp, "default-state", "board.db"); cfg.DB != want {
		t.Errorf("db = %s, want %s", cfg.DB, want)
	}
}

func TestLoadFromTOML(t *testing.T) {
	tmp := isolate(t)
	path := filepath.Join(tmp, "config.toml")
	write(t, path, `host = "0.0.0.0"
port = 9001
db = "`+tmp+`/data/board.db"
repo_roots = ["~/code", "/srv/repos"]
tmux_session = "main"
private_tmux = false
mouse = true
tracked = ["team"]
spotify = true
embed = true
[profiles]
team = "claude-team"
personal = "claude-personal --verbose"
`)
	cfg := load(t, path)
	home, _ := os.UserHomeDir()
	if cfg.Host != "0.0.0.0" || cfg.Port != 9001 || cfg.URL() != "http://0.0.0.0:9001" {
		t.Errorf("address = %s %d", cfg.Host, cfg.Port)
	}
	if cfg.DB != filepath.Join(tmp, "data", "board.db") || cfg.SessionsDir() != filepath.Join(tmp, "data", "sessions") {
		t.Errorf("db = %s, sessions = %s", cfg.DB, cfg.SessionsDir())
	}
	if want := []Profile{{"team", "claude-team"}, {"personal", "claude-personal --verbose"}}; !reflect.DeepEqual(cfg.Profiles, want) {
		t.Errorf("profiles = %v, want the order of the file", cfg.Profiles)
	}
	if want := []string{filepath.Join(home, "code"), "/srv/repos"}; !reflect.DeepEqual(cfg.RepoRoots, want) {
		t.Errorf("repo roots = %v", cfg.RepoRoots)
	}
	if cfg.TmuxSession != "main" || cfg.PrivateTmux || cfg.TmuxSocket() != "" {
		t.Errorf("tmux = %q %v %q", cfg.TmuxSession, cfg.PrivateTmux, cfg.TmuxSocket())
	}
	if !cfg.Spotify {
		t.Error("spotify = true was not read")
	}
	if !cfg.Embed {
		t.Error("embed = true was not read")
	}
	if !cfg.Mouse {
		t.Error("mouse = true was not read")
	}
	if !reflect.DeepEqual(cfg.Tracked, []string{"team"}) {
		t.Errorf("tracked = %v", cfg.Tracked)
	}
}

func TestPartialTOMLKeepsDefaults(t *testing.T) {
	tmp := isolate(t)
	path := filepath.Join(tmp, "config.toml")
	write(t, path, "port = \"8123\"\ndb = \"~/x/board.db\"\n")
	cfg := load(t, path)
	home, _ := os.UserHomeDir()
	if cfg.Port != 8123 || cfg.Host != "127.0.0.1" || cfg.DB != filepath.Join(home, "x", "board.db") {
		t.Errorf("got %d %s %s", cfg.Port, cfg.Host, cfg.DB)
	}
	if !reflect.DeepEqual(cfg.Profiles, []Profile{{"default", "claude"}}) {
		t.Errorf("profiles = %v", cfg.Profiles)
	}
}

func TestDoneHideAfter(t *testing.T) {
	tmp := isolate(t)
	path := filepath.Join(tmp, "config.toml")
	eq := func(text string, want time.Duration) {
		t.Helper()
		write(t, path, text)
		if got := load(t, path).DoneHideAfter; got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	eq("", 12*time.Hour)
	eq("done_hide_after = \"90m\"\n", 90*time.Minute)
	eq("done_hide_after = 0\n", 0)
	eq("done_hide_after = \"0\"\n", 0)
	for _, bad := range []string{"done_hide_after = \"soon\"\n", "done_hide_after = 12\n", "done_hide_after = \"-1h\"\n"} {
		write(t, path, bad)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "done_hide_after") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestBrokenFileIsAnError(t *testing.T) {
	tmp := isolate(t)
	path := filepath.Join(tmp, "config.toml")
	write(t, path, "port = [1]\n")
	if _, err := Load(path); err == nil {
		t.Error("a port that is a list was accepted")
	}
	write(t, path, "host = \n")
	if _, err := Load(path); err == nil {
		t.Error("invalid TOML was accepted")
	}
}

func TestEnvOverrides(t *testing.T) {
	tmp := isolate(t)
	path := filepath.Join(tmp, "config.toml")
	write(t, path, "port = 9001\ndb = \""+tmp+"/from-file.db\"\n")
	t.Setenv("HC_PORT", "9555")
	t.Setenv("HC_DB", filepath.Join(tmp, "from-env", "b.db"))
	cfg := load(t, path)
	if cfg.Port != 9555 || cfg.DB != filepath.Join(tmp, "from-env", "b.db") {
		t.Errorf("got %d %s", cfg.Port, cfg.DB)
	}
	t.Setenv("HC_DB", "~/elsewhere/b.db")
	home, _ := os.UserHomeDir()
	if cfg := load(t, filepath.Join(tmp, "missing.toml")); cfg.DB != filepath.Join(home, "elsewhere", "b.db") {
		t.Errorf("db = %s", cfg.DB)
	}
}

func TestProfileFor(t *testing.T) {
	two := &Config{Profiles: []Profile{{"team", "claude-team"}, {"personal", "claude-personal"}}}
	withDefault := &Config{Profiles: []Profile{{"team", "claude-team"}, {"default", "claude"}}}
	suffix := &Config{Profiles: []Profile{{"team", "claude-team"}, {"dreamteam", "claude-dreamteam"}}}
	for _, c := range []struct {
		cfg  *Config
		dir  string
		want string
	}{
		{two, "/Users/x/.claude-team", "team"},
		{two, "/Users/x/.claude-team/", "team"},
		{two, "/Users/x/.claude-personal", "personal"},
		{two, "", "team"},
		{two, "/Users/x/.claude", "team"},
		{withDefault, "", "default"},
		{withDefault, "/Users/x/.claude", "default"},
		{withDefault, "/Users/x/.claude-team", "team"},
		{&Config{}, "/x/.claude-team", "default"},
		{suffix, "/Users/x/.claude-dreamteam", "dreamteam"},
	} {
		if got := c.cfg.ProfileFor(c.dir); got != c.want {
			t.Errorf("ProfileFor(%q) = %q, want %q", c.dir, got, c.want)
		}
	}
}

func TestLauncher(t *testing.T) {
	cfg := &Config{Profiles: []Profile{{"team", "claude-team"}, {"personal", "claude-personal"}}}
	if cfg.Launcher("personal") != "claude-personal" || cfg.Launcher("gone") != "claude-team" || (&Config{}).Launcher("x") != "claude" {
		t.Error("the launcher of a profile is wrong")
	}
}

// Plugins keep the order of the file.
func TestPlugins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[[plugins]]\nname = \"Watch\"\ncommand = \"mytool\"\nstatus = \"mytool status\"\ngraphics = true\nenter = true\nkey = \"f2\"\n[[plugins]]\nname = \"Top\"\ncommand = \"top\"\nkey = \"ctrl-g\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Plugin{{Name: "Watch", Command: "mytool", Status: "mytool status", Graphics: true, Enter: true, Key: "f2"}, {Name: "Top", Command: "top", Key: "ctrl-g"}}
	if !slices.Equal(cfg.Plugins, want) {
		t.Errorf("plugins = %+v", cfg.Plugins)
	}
}

// A plugin that cannot run, or whose tab would read as another one, is refused.
func TestPluginErrors(t *testing.T) {
	entry := func(name, command string) string {
		return fmt.Sprintf("[[plugins]]\nname = %q\ncommand = %q\n", name, command)
	}
	for body, want := range map[string]string{
		entry("", "top"):                           "needs a name",
		entry("Top", " "):                          "needs a command",
		entry("All", "top"):                        "another tab",
		entry("Top", "top") + entry("Top", "htop"): "two plugins",
		entry("work", "top") + "[profiles]\nwork = \"claude\"\n":                        "another tab",
		entry("Top", "top") + "key = \"ctrl-c\"\n":                                      `"Top" cannot have the key`,
		entry("Top", "top") + "key = \"ctrl-]\"\n":                                      `"Top" cannot have the key`,
		entry("Top", "top") + "key = \"x\"\n":                                           `"Top" cannot have the key`,
		entry("Top", "top") + "key = \"f13\"\n":                                         `"Top" cannot have the key`,
		entry("Top", "top") + "key = \"f2\"\n" + entry("Git", "tig") + "key = \"f2\"\n": `"Top" and "Git" have the same key`,
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one with %q", body, err, want)
		}
	}
}

func loadBody(t *testing.T, body string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestKeys(t *testing.T) {
	cfg, err := loadBody(t, "[keys]\ndetach = \"ctrl-q\"\nattach = [\"e\", \"f3\"]\npin = []\n[[plugins]]\nname = \"Top\"\ncommand = \"top\"\nkey = \"ctrl-n\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for action, want := range map[keys.Action][]keys.Key{
		keys.Detach: {"ctrl-q"}, keys.Attach: {"e", "f3"}, keys.Pin: {}, keys.Reply: {"r"},
	} {
		if got := cfg.Keys.Of(action); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", action, got, want)
		}
	}
}

// A mistake in the keys names the line and the key.
func TestKeyErrors(t *testing.T) {
	plugin := "[[plugins]]\nname = \"Top\"\ncommand = \"top\"\nkey = \"f2\"\n"
	for body, want := range map[string]string{
		"mouse = true\n\n[keys] # mine\nattach = \"e\"\ndetatch = \"ctrl-q\"\n": `line 5: "detatch" is not an action`,
		"[keys]\nattach = [\"e\",\n\"ctrl+x\"]\n":                               `line 2: attach: "ctrl+x" is not a key`,
		"[profiles]\nattach = \"claude\"\n[keys]\n\"attach\" = \"r\"\n":         `line 4: "r" is the key of both attach and reply`,
		"keys.attach = \"r\"\n":                                                 `line 1: "r" is the key`,
		"\nkeys = { attach = \"r\" }\n":                                         `line 2: "r" is the key`,
		"[keys]\nattach = 3\n":                                                  "3 is not a key",
		"[keys]\nattach = \"f2\"\n" + plugin:                                    `line 2: "f2" is the key of both attach and the plugin "Top"`,
	} {
		if _, err := loadBody(t, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one with %q", body, err, want)
		}
	}
	if _, err := loadBody(t, "[keys]\nattach = 3\n"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("a key that is no text: %v", err)
	}
}
