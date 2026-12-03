package transcript

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
)

// titleScan is how far back from its end a transcript seen for the first time is read for its titles:
// Claude Code writes them again and again, so the latest ones are near the end.
var titleScan int64 = 8 << 20

// Titles are the names Claude Code gives a session in its transcript, the ones /resume shows: the
// title its model wrote, and the one /rename set. Empty when there is none.
type Titles struct {
	AI     string
	Custom string
}

// ReadTitles reads the titles a transcript holds from an offset on, the latest of each kind, and returns
// the offset to read from next time: the end of its last whole line. A negative offset reads only its end.
func ReadTitles(path string, from int64) (Titles, int64) {
	var found Titles
	fh, err := os.Open(path)
	if err != nil {
		return found, from
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return found, from
	}
	size := info.Size()
	if from > size {
		from = 0 // written anew
	}
	skip := false // the first line read may start before the offset
	if from < 0 || size-from > titleScan {
		from, skip = max(0, size-titleScan), size > titleScan
	}
	raw := make([]byte, size-from)
	if _, err := io.ReadFull(io.NewSectionReader(fh, from, size-from), raw); err != nil {
		return found, from
	}
	end := bytes.LastIndexByte(raw, '\n') + 1
	lines := bytes.Split(raw[:end], []byte("\n"))
	if skip && len(lines) > 0 {
		lines = lines[1:]
	}
	for _, line := range lines {
		if !bytes.Contains(line, []byte(`-title"`)) {
			continue
		}
		var e struct {
			Type        string `json:"type"`
			AITitle     string `json:"aiTitle"`
			CustomTitle string `json:"customTitle"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch title := strings.TrimSpace(strings.Join(strings.Fields(e.AITitle+e.CustomTitle), " ")); {
		case title == "":
		case e.Type == "ai-title":
			found.AI = title
		case e.Type == "custom-title":
			found.Custom = title
		}
	}
	return found, from + int64(end)
}
