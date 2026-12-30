package tmux

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/rouxlabs/headcoach/internal/keys"
)

func TestAttachCommandShowsTheWayOutAndAttachQuietDoesNot(t *testing.T) {
	quiet := []string{"tmux", "-S", "/tmp/s", "attach-session", "-t", "%1"}
	if got := AttachQuiet("%1", "/tmp/s"); !reflect.DeepEqual(got, quiet) {
		t.Errorf("AttachQuiet = %v, want %v", got, quiet)
	}
	want := append(quiet, ";", "display-message", "-d", "3000", "Ctrl-] returns to where you came from, Ctrl-\\ lists the recent tasks, Ctrl-^ goes to the last one")
	if got := AttachCommand("%1", "/tmp/s", keys.Map{}); !reflect.DeepEqual(got, want) {
		t.Errorf("AttachCommand = %v, want %v", got, want)
	}
}

func TestQuietDetach(t *testing.T) {
	var out bytes.Buffer
	w := QuietDetach(&out)
	for _, chunk := range []string{"\x1b[?1049l[deta", "ched (from session 0123abcd-demo)]\n", "[lost tty]\n", "[detached]\n", "[exited]\n"} {
		if n, err := w.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if got, want := out.String(), "\x1b[?1049l[lost tty]\n[exited]\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTypeTextTypesWhatTmuxWouldReadAsFlagsOrSeparators(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hc") // a socket path has a short limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket, out := filepath.Join(dir, "s"), filepath.Join(dir, "out")
	if _, err := run(socket, "", "new-session", "-d", "-s", "t", "cat > "+out); err != nil {
		t.Fatal(err)
	}
	defer run(socket, "", "kill-server")
	c := &Client{}
	for _, text := range []string{"-1 is fine", " -H", "both;", ";", "a;b", `C:\tmp\;;`} {
		if err := c.TypeText("t", text, socket); err != nil {
			t.Fatalf("TypeText(%q): %v", text, err)
		}
	}
	if _, err := run(socket, "", "send-keys", "-t", "t", "Enter", "C-d"); err != nil {
		t.Fatal(err)
	}
	want := "-1 is fine -Hboth;;a;bC:\\tmp\\;;\n"
	for i := 0; i < 50; i++ {
		if got, _ := os.ReadFile(out); string(got) == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, _ := os.ReadFile(out)
	t.Errorf("typed %q, want %q", got, want)
}

func TestSendTextTypesNoControlCharacter(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hc") // a socket path has a short limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket, out := filepath.Join(dir, "s"), filepath.Join(dir, "out")
	if _, err := run(socket, "", "new-session", "-d", "-s", "t", "cat > "+out); err != nil {
		t.Fatal(err)
	}
	defer run(socket, "", "kill-server")
	c := &Client{}
	// An end of paste and a carriage return would submit the first part early.
	if err := c.SendText("t", "first\x1b[201~\rsecond\x1b]52;c;aGk=\x07", socket); err != nil {
		t.Fatal(err)
	}
	if err := c.SendText("t", "\x1b\x07", socket); err == nil {
		t.Error("typed a message of control characters only")
	}
	if _, err := run(socket, "", "send-keys", "-t", "t", "C-d"); err != nil {
		t.Fatal(err)
	}
	want := "first[201~second]52;c;aGk=\n"
	for i := 0; i < 50; i++ {
		if got, _ := os.ReadFile(out); string(got) == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, _ := os.ReadFile(out)
	t.Errorf("typed %q, want %q", got, want)
}

func direnvDiffOf(t *testing.T, prev, next map[string]string) string {
	t.Helper()
	data, err := json.Marshal(map[string]map[string]string{"p": prev, "n": next})
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	w := zlib.NewWriter(&packed)
	w.Write(data)
	w.Close()
	return "DIRENV_DIFF=" + base64.URLEncoding.EncodeToString(packed.Bytes())
}

func TestCleanLeavesOutTheTerminalAndAgentItRunsIn(t *testing.T) {
	diff := direnvDiffOf(t, map[string]string{"PATH": "/usr/bin:/bin", "GONE": "back"},
		map[string]string{"PATH": "/w/repo/bin:/usr/bin:/bin", "CLOUDSDK_ACTIVE_CONFIG_NAME": "repo",
			"DIRENV_DIR": "-/w/repo"})
	env := []string{
		"PATH=/w/repo/bin:/usr/bin:/bin", "HOME=/Users/x", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8",
		"SSH_AUTH_SOCK=/tmp/agent", "ANTHROPIC_API_KEY=k", "HC_URL=http://127.0.0.1:7337", "COLORTERM=truecolor",
		"CLOUDSDK_ACTIVE_CONFIG_NAME=repo", "TMUX=/tmp/tmux-1/default,1,0", "TMUX_PANE=%3",
		"HERDR_PANE_ID=wB:p3", "HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_ENV=1", "DIRENV_DIR=-/w/repo",
		"DIRENV_FILE=/w/repo/.envrc", diff, "CLAUDECODE=1", "CLAUDE_CODE_SSE_PORT=1234",
		"CLAUDE_CONFIG_DIR=/Users/x/.claude-work", "AI_AGENT=claude-code", "HC_IGNORE=1", "HC_TASK=1a2b3c4d",
		"TERM_SESSION_ID=w0t0p0", "VSCODE_GIT_IPC_HANDLE=/tmp/vscode", "GIT_ASKPASS=/vscode/askpass.sh",
		"PWD=/w/repo", "SHLVL=3",
	}
	want := []string{
		"PATH=/usr/bin:/bin", "HOME=/Users/x", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8", "SSH_AUTH_SOCK=/tmp/agent",
		"ANTHROPIC_API_KEY=k", "HC_URL=http://127.0.0.1:7337", "COLORTERM=truecolor", "GONE=back",
	}
	if got := cleanEnv(env); !reflect.DeepEqual(got, want) {
		t.Errorf("cleanEnv =\n%v\nwant\n%v", got, want)
	}
	// A DIRENV_DIFF it cannot read undoes nothing.
	if got := cleanEnv([]string{"A=1", "DIRENV_DIFF=%%%"}); !reflect.DeepEqual(got, []string{"A=1"}) {
		t.Errorf("cleanEnv = %v", got)
	}
}

// privateSocket is a socket for a server of the test's own, killed when the test ends.
func privateSocket(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hc") // a socket path has a short limit
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s")
	t.Cleanup(func() {
		run(socket, "", "kill-server")
		os.RemoveAll(dir)
	})
	return socket
}

// newSessionEnv opens a session with NewSession whose window writes its environment down, and returns it.
func newSessionEnv(t *testing.T, socket string) map[string]string {
	t.Helper()
	out := filepath.Join(filepath.Dir(socket), "env")
	c := &Client{}
	_, err := c.NewSession(Window{Name: "t", Command: "env > " + out + ".tmp && mv " + out + ".tmp " + out + "; sleep 5",
		Env: []string{"HC_TASK=1a2b3c4d"}, Socket: socket, Conf: filepath.Join(filepath.Dir(socket), "tmux.conf")})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if data, err := os.ReadFile(out); err == nil {
			env := map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				name, value, _ := strings.Cut(line, "=")
				env[name] = value
			}
			return env
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the window never wrote its environment")
	return nil
}

func TestNewSessionStartsTheServerWithoutTheEnvironmentOfItsStarter(t *testing.T) {
	socket := privateSocket(t)
	t.Setenv("HERDR_PANE_ID", "wB:p3")
	t.Setenv("CLAUDE_CONFIG_DIR", "/Users/x/.claude-work")
	t.Setenv("HC_STARTER_KEPT", "yes")
	env := newSessionEnv(t, socket)
	for _, name := range []string{"HERDR_PANE_ID", "CLAUDE_CONFIG_DIR"} {
		if value, ok := env[name]; ok {
			t.Errorf("the window has %s=%s", name, value)
		}
	}
	if env["HC_STARTER_KEPT"] != "yes" || env["HC_TASK"] != "1a2b3c4d" {
		t.Errorf("the window lost what it should keep: %v", env)
	}
}

func TestNewSessionCleansAServerStartedWithTheEnvironmentOfItsStarter(t *testing.T) {
	socket := privateSocket(t)
	// The way an older hc started it: with the environment of the Herdr pane it ran in.
	start := exec.Command("tmux", "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", "old", "sleep 30")
	start.Env = append(os.Environ(), "HERDR_PANE_ID=wB:p3", "HERDR_SOCKET_PATH=/run/herdr.sock", "CLAUDECODE=1",
		"DIRENV_DIR=-/w/repo", "HC_STARTER_KEPT=yes", "HC_DIRENV_SET=repo", "HC_DIRENV_CHANGED=repo",
		direnvDiffOf(t, map[string]string{"HC_DIRENV_CHANGED": "before", "HC_DIRENV_UNSET": "before"},
			map[string]string{"HC_DIRENV_SET": "repo", "HC_DIRENV_CHANGED": "repo"}))
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	env := newSessionEnv(t, socket)
	for _, name := range []string{"HERDR_PANE_ID", "HERDR_SOCKET_PATH", "CLAUDECODE", "DIRENV_DIR", "DIRENV_DIFF",
		"HC_DIRENV_SET"} {
		if value, ok := env[name]; ok {
			t.Errorf("the window has %s=%s", name, value)
		}
	}
	kept := []string{env["HC_STARTER_KEPT"], env["HC_DIRENV_CHANGED"], env["HC_DIRENV_UNSET"]}
	if !reflect.DeepEqual(kept, []string{"yes", "before", "before"}) {
		t.Errorf("the window has %v, want what was there before direnv", kept)
	}
	global, err := run(socket, "", "show-environment", "-g")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(global, "HERDR_") || strings.Contains(global, "CLAUDECODE") {
		t.Errorf("the server still has them:\n%s", global)
	}
}

// The board's own server binds the switcher of recent tasks, runs the hc it is given, and a server
// already running takes a new config at the next session.
func TestPrivateServerBindsTheSwitcher(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hc") // a socket path has a short limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket, conf := filepath.Join(dir, "s"), filepath.Join(dir, "tmux.conf")
	defer run(socket, "", "kill-server")
	version, _ := run("", "", "-V")
	switcher := popups(version)
	c := &Client{}
	// The second hc is one tmux cannot quote: the first one goes, the PATH finds hc.
	for _, bin := range []string{"/opt/hc one/hc", "/opt/hc two/hc", "/opt/it's/hc"} {
		if _, err := c.NewSession(Window{Name: "t", Command: "sleep 30", Socket: socket, Conf: conf, Bin: bin}); err != nil {
			t.Fatal(err)
		}
		got, _ := run(socket, "", "show-environment", "-g", "HC_BIN")
		want := "HC_BIN=" + bin
		if !switcher || strings.Contains(bin, "'") {
			want = ""
		}
		if got != want && !(want == "" && strings.HasPrefix(got, "-HC_BIN")) {
			t.Errorf("HC_BIN = %q, want %q", got, want)
		}
	}
	keys, err := run(socket, "", "list-keys", "-T", "root")
	if err != nil {
		t.Fatal(err)
	}
	// tmux 3.8 pads the columns of each line.
	lines := strings.Split(keys, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	keys = strings.Join(lines, "\n")
	if !strings.Contains(keys, "bind-key -T root C-] ") {
		t.Errorf("Ctrl-] does not leave: %s", keys)
	}
	if !switcher {
		t.Skipf("%s has no popup for the switcher", version)
	}
	// Ctrl-\ opens the switcher in a popup; Ctrl-^ and Ctrl-Tab go straight back to the last task.
	for key, pieces := range map[string][]string{
		`C-\\`:  {"set-environment -F HC_CLIENT", "display-popup -EE", "/bin/sh -c", "switch --popup"},
		"C-^":   {"set-environment -F HC_CLIENT", "run-shell -b", "switch --last"},
		"C-Tab": {"set-environment -F HC_CLIENT", "run-shell -b", "switch --last"},
	} {
		line := ""
		for _, l := range strings.Split(keys, "\n") {
			if strings.HasPrefix(l, "bind-key -T root "+key+" ") {
				line = l
			}
		}
		for _, piece := range pieces {
			if !strings.Contains(line, piece) {
				t.Errorf("%s lacks %q: %q", key, piece, line)
			}
		}
	}
}

func TestPrivateConfLeavesAPathTmuxCannotQuoteToThePath(t *testing.T) {
	for _, bin := range []string{"", "/opt/it's/hc", "/opt/a\nb/hc"} {
		if conf := privateConf(bin, true, keys.Map{}); strings.Contains(conf, "HC_BIN '") || !strings.Contains(conf, "switch --popup") ||
			!strings.Contains(conf, "switch --last") {
			t.Errorf("privateConf(%q) = %s", bin, conf)
		}
	}
}

// A tmux older than 3.2 has no popup for the switcher.
func TestTheSwitcherNeedsTmux32(t *testing.T) {
	for version, want := range map[string]bool{"tmux 3.6b": true, "tmux 3.2a": true, "tmux next-3.7": true,
		"tmux master": true, "tmux 4.0": true, "tmux 3.10": true, "tmux 3.1c": false, "tmux 3.0a": false, "tmux 2.9": false} {
		if got := popups(version); got != want {
			t.Errorf("popups(%q) = %v", version, got)
		}
	}
	if conf := privateConf("/opt/hc", false, keys.Map{}); conf != privateBase+"bind-key -n 'C-]' detach-client\n" {
		t.Errorf("without popups, the config is:\n%s", conf)
	}
}

// The switcher moves or hands over the terminal its key came from, not another one attached to the same
// server.
func TestReplaceClientHandsOverTheClientNamed(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "hc") // a socket path has a short limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	defer run(socket, "", "kill-server")
	for _, name := range []string{"one", "two", "three"} {
		if _, err := run(socket, "", "new-session", "-d", "-s", name, "sleep 30"); err != nil {
			t.Fatal(err)
		}
	}
	terminals := map[string]*os.File{}
	for _, name := range []string{"one", "two"} {
		cmd := exec.Command("tmux", "-S", socket, "attach-session", "-t", name)
		cmd.Env = append(AttachEnv(), "TERM=xterm-256color")
		term, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		defer term.Close()
		go io.Copy(io.Discard, term) // a terminal nobody reads stalls tmux
		terminals[name] = term
		defer cmd.Process.Kill()
	}
	clients := func() map[string]string { // session: client
		out, _ := run(socket, "", "list-clients", "-F", "#{session_name} #{client_name}")
		found := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			if fields := strings.Fields(line); len(fields) == 2 {
				found[fields[0]] = fields[1]
			}
		}
		return found
	}
	var attached map[string]string
	for i := 0; i < 100 && len(attached) < 2; i++ {
		time.Sleep(20 * time.Millisecond)
		attached = clients()
	}
	if len(attached) != 2 {
		t.Fatalf("attached clients: %v", attached)
	}
	// Two is the most recently active session: a guess would hand it over.
	if _, err := run(socket, "", "send-keys", "-t", "two", "x"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", socket+",1,0")
	pane, err := run(socket, "", "display-message", "-p", "-t", "three", "#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	if err := SwitchClient(attached["one"], strings.TrimSpace(pane)); err != nil {
		t.Fatal(err)
	}
	if now := clients(); len(now) != 2 || now["three"] != attached["one"] || now["two"] != attached["two"] {
		t.Errorf("after the switch, clients: %v", now)
	}
	out := filepath.Join(dir, "out")
	if err := ReplaceClient(attached["one"], "echo replaced > "+out); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if got, _ := os.ReadFile(out); string(got) == "replaced\n" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, _ := os.ReadFile(out); string(got) != "replaced\n" {
		t.Errorf("the command did not run: %q", got)
	}
	if left := clients(); len(left) != 1 || left["two"] != attached["two"] {
		t.Errorf("clients left: %v, want two's %s", left, attached["two"])
	}
}

// A server that runs takes the keys of a new config: the old key that leaves goes back to the session.
func TestARunningServerTakesOtherKeys(t *testing.T) {
	socket := privateSocket(t)
	conf := filepath.Join(filepath.Dir(socket), "tmux.conf")
	keymap, err := keys.Read(map[string][]string{"detach": {"ctrl-q", "f2"}, "last_task": {"ctrl-_"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&Client{}).NewSession(Window{Name: "t", Command: "sleep 30", Socket: socket, Conf: conf}); err != nil {
		t.Fatal(err)
	}
	if err := (&Client{Keys: keymap}).Configure(socket, conf, ""); err != nil {
		t.Fatal(err)
	}
	out, err := run(socket, "", "list-keys", "-T", "root")
	if err != nil {
		t.Fatal(err)
	}
	bound := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if words := strings.Fields(line); len(words) > 4 {
			bound[words[3]] = words[4]
		}
	}
	want := map[string]string{"C-q": "detach-client", "F2": "detach-client", "C-]": "", "C-^": "", "C-Tab": ""}
	if version, _ := run("", "", "-V"); popups(version) {
		want["C-_"], want[`C-\\`] = "set-environment", "set-environment"
	}
	for key, command := range want {
		if bound[key] != command {
			t.Errorf("%s runs %q, want %q", key, bound[key], command)
		}
	}
	hint := AttachCommand("%1", socket, keymap)
	if last := hint[len(hint)-1]; last != "Ctrl-q returns to where you came from, Ctrl-\\ lists the recent tasks, Ctrl-_ goes to the last one" {
		t.Errorf("the hint is %q", last)
	}
	if !Hinted(hint) || Hinted(AttachQuiet("%1", socket)) || Hinted(nil) {
		t.Error("the hint is not told from the rest of the command")
	}
}
