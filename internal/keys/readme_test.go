package keys

import (
	"os"
	"strings"
	"testing"
)

// The README lists every action with its default keys.
func TestTheReadmeListsTheActions(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range Bindings {
		var ks []string
		for _, k := range b.Keys {
			ks = append(ks, "`"+string(k)+"`")
		}
		if row := "| `" + string(b.Action) + "` | " + strings.Join(ks, " ") + " | " + b.Does + " |\n"; !strings.Contains(string(raw), row) {
			t.Errorf("the README lacks the row:\n%s", row)
		}
	}
}
