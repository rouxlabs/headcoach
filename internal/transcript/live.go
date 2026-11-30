package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	gmtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Piece is what a reader that follows a transcript as it grows takes from one line: a text block the
// agent wrote, a tool call it made, something from the user's side that starts a turn, or a message
// typed while the agent worked, which it reads at its next step.
type Piece struct {
	Kind string // "text", "tool", "user", "queued", or "enqueued" when Claude Code queues a message it reads later
	Text string // the text block as the agent wrote it, or the words of a "user" or "queued" piece
}

// Pieces returns what one line of a transcript holds, in order. A sub-agent's lines, Claude Code's own
// notes and a tool's result give none.
func Pieces(line []byte) []Piece {
	var e entry
	if json.Unmarshal(line, &e) != nil || e.IsSidechain || e.IsMeta || e.IsSummary {
		return nil
	}
	if e.typed() {
		if said := userText(e.Attachment.Prompt); strings.TrimSpace(said) != "" {
			return []Piece{{Kind: "queued", Text: said}}
		}
		return nil
	}
	// Claude Code notes a message it queues while it works at once, before it reads it.
	if e.Type == "queue-operation" && e.Operation == "enqueue" {
		if said := userText(e.Content); strings.TrimSpace(said) != "" {
			return []Piece{{Kind: "enqueued", Text: said}}
		}
		return nil
	}
	if e.Message == nil {
		return nil
	}
	switch e.Type {
	case "user":
		// A prompt, a slash command, an interrupt or a notice: anything but the result of a tool.
		if said := userText(e.Message.Content); strings.TrimSpace(said) != "" {
			return []Piece{{Kind: "user", Text: said}}
		}
	case "assistant":
		var out []Piece
		for _, b := range blocks(e.Message.Content) {
			said, _ := b.Text.(string)
			switch {
			case b.Type == "text" && strings.TrimSpace(said) != "":
				out = append(out, Piece{Kind: "text", Text: said})
			case b.Type == "tool_use":
				out = append(out, Piece{Kind: "tool"})
			}
		}
		return out
	}
	return nil
}

var (
	// detailsRe is a <details> block, where the agent puts the long version for the screens: one that
	// starts a line runs to its end tag, or to the end when left open; one in a sentence needs its end
	// tag, as a tag named in a sentence is no block.
	detailsRe = regexp.MustCompile(`(?ims)^[ \t]*<details\b.*?(</details\s*>|\z)|<details\b.*?</details\s*>`)
	urlRe     = regexp.MustCompile(`(?i)\b(https?://|www\.)\S+`)
	uuidRe    = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	hexRe     = regexp.MustCompile(`(?i)\b[0-9a-f]{7,40}\b`)
	// emptyRe is what stripping an id or a link can leave behind: empty brackets or quotes.
	emptyRe = regexp.MustCompile("\\(\\s*\\)|\\[\\s*\\]|\"\\s*\"|`\\s*`")
	// spaceBeforeRe is a space before a mark that follows a word.
	spaceBeforeRe = regexp.MustCompile(`\s+([.,;:!?])`)
	// repeatRe is a run of marks that stripping left behind, such as ", ." or ". .".
	repeatRe = regexp.MustCompile(`([.,;:!?])(\s*[.,;:])+`)
)

// Speakable turns what the agent wrote into plain text to read aloud: no <details> block, no code
// block, no markdown, no link, no id. Each paragraph, heading, list item or table cell ends as a sentence.
func Speakable(written string) string {
	written = detailsRe.ReplaceAllString(written, "")
	source := []byte(written)
	doc := markdown.Parser().Parse(gmtext.NewReader(source))
	var units []string
	var unit strings.Builder
	code := 0 // inside inline code, where a backslash or an & is what it is
	end := func() {
		if said := spoken(unit.String()); said != "" {
			units = append(units, said)
		}
		unit.Reset()
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch n := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock, *ast.RawHTML, *ast.AutoLink, *ast.Image, *ast.ThematicBreak:
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			if entering {
				code++
			} else {
				code--
			}
		case *ast.Text:
			if entering {
				value := n.Segment.Value(source)
				if code == 0 {
					// As a page shows it: &amp; is &, \_ is _.
					value = util.UnescapePunctuations(util.ResolveNumericReferences(util.ResolveEntityNames(value)))
				}
				unit.Write(value)
				if n.SoftLineBreak() || n.HardLineBreak() {
					unit.WriteByte(' ')
				}
			}
		case *ast.String:
			if entering {
				unit.Write(n.Value)
			}
		case *ast.Paragraph, *ast.Heading, *ast.TextBlock, *extast.TableCell:
			if !entering {
				end()
			}
		}
		return ast.WalkContinue, nil
	})
	end()
	return strings.Join(units, " ")
}

// spoken cleans one sentence: links and ids out, what they leave behind tidied, and a full stop at
// the end when it has no mark of its own.
func spoken(s string) string {
	s = urlRe.ReplaceAllString(s, "")
	s = uuidRe.ReplaceAllString(s, "")
	s = hexRe.ReplaceAllStringFunc(s, func(word string) string {
		// A word of hex letters only, such as "decade", or a number, is no id.
		if strings.IndexFunc(word, unicode.IsDigit) < 0 || strings.IndexFunc(word, unicode.IsLetter) < 0 {
			return word
		}
		return ""
	})
	s = emptyRe.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	s = spaceBeforeRe.ReplaceAllString(s, "$1")
	s = repeatRe.ReplaceAllString(s, "$1")
	s = strings.TrimLeft(s, ".,;: ")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.ContainsRune(".!?:;…", []rune(s)[len([]rune(s))-1]) {
		s += "."
	}
	return s
}
