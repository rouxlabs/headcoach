package testenv

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

const module = "github.com/rouxlabs/headcoach/"

// goList runs go list at the root of the module and returns its lines.
func goList(t *testing.T, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = "../.."
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func TestHcLinksNoTestCode(t *testing.T) {
	deps := goList(t, "-deps", "./cmd/hc")
	for _, name := range []string{"testing", module + "internal/testenv"} {
		if slices.Contains(deps, name) {
			t.Errorf("hc links %s", name)
		}
	}
}

// The tests of a package that can reach the board need a TestMain that calls Main.
func TestEveryTestNearTheBoardGoesThroughMain(t *testing.T) {
	for _, line := range goList(t, "-test", "-f", `{{.ImportPath}} {{join .Deps " "}}`, "./...") {
		fields := strings.Fields(line)
		if strings.HasSuffix(fields[0], ".test") && slices.Contains(fields, module+"internal/config") &&
			!slices.Contains(fields, module+"internal/testenv") {
			t.Errorf("%s has no TestMain that calls testenv.Main", fields[0])
		}
	}
}

func TestTheFolderGoesWithTheTests(t *testing.T) {
	tmp := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run", "^$")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	left, err := os.ReadDir(tmp)
	if err != nil || len(left) > 0 {
		t.Errorf("left in TMPDIR: %v %v", left, err)
	}
}
