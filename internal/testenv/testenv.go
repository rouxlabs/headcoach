// Package testenv keeps the tests off the board of the computer they run on. Only tests import it.
package testenv

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Main runs the tests of a package, for its TestMain, away from the real board: its state, its config, its
// daemon, Claude Code's settings. An agent runs the tests inside a session whose environment points at them.
func Main(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "hc-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	keepOffTheRealBoard(dir)
	return m.Run()
}

// keepOffTheRealBoard points every place hc looks at into dir, and the daemon's address at a port nothing
// listens on. A test that sets its own still wins.
func keepOffTheRealBoard(dir string) {
	for name, value := range map[string]string{
		"HC_STATE_DIR":    filepath.Join(dir, "state"),
		"HC_DATA_DIR":     filepath.Join(dir, "data"),
		"HC_CONFIG":       filepath.Join(dir, "config.toml"),
		"XDG_STATE_HOME":  filepath.Join(dir, "xdg-state"),
		"XDG_DATA_HOME":   filepath.Join(dir, "xdg-data"),
		"XDG_CONFIG_HOME": filepath.Join(dir, "xdg-config"),
		"HC_URL":          "http://127.0.0.1:9",
		// Claude Code's own: hc hooks install writes its settings.json.
		"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude"),
	} {
		os.Setenv(name, value)
	}
	// git exports these to a hook or a rebase --exec: a test's git would act on the repo hc is built in.
	for _, name := range []string{"HC_DB", "HC_PORT", "HC_TASK", "HC_HANDOFF", "HC_CLIENT",
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_PREFIX"} {
		os.Unsetenv(name)
	}
}
