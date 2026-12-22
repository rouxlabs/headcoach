package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/rouxlabs/headcoach/internal/client"
)

// chatModel is a board with a chat corner whose status command prints out.
func chatModel(t *testing.T, out string, err error) (model, *[]string) {
	t.Helper()
	var ran []string
	saved := runChat
	runChat = func(_ context.Context, command string) ([]byte, error) {
		ran = append(ran, command)
		return []byte(out), err
	}
	t.Cleanup(func() { runChat = saved })
	m := newModel(client.New("http://127.0.0.1:1"))
	m.chat.Chat = Chat{Status: "chat unread", Open: "chat tui"}
	return m, &ran
}

// read runs the status command as the poll does, and hands its answer to the board.
func read(t *testing.T, m model) model {
	t.Helper()
	m, cmd, took := m.chatUpdate(chatPollMsg{})
	if !took || cmd == nil {
		t.Fatal("the poll did not run the status command")
	}
	m, _, _ = m.chatUpdate(m.chatCmdResult(t))
	return m
}

// chatCmdResult runs the status command the way readChat's command would.
func (m model) chatCmdResult(t *testing.T) chatMsg {
	t.Helper()
	m.chat.reading = false
	msg, ok := m.readChat()().(chatMsg)
	if !ok {
		t.Fatal("the status command gave no chatMsg")
	}
	return msg
}

func TestChatText(t *testing.T) {
	for in, want := range map[string]string{
		"2 mentions\n":                    "2 mentions",
		"  3 unread  \nsecond line\n":     "3 unread",
		"\x1b[31m1 mention\x1b[0m\n":      "1 mention",
		"bell\a and\ttab":                 "bell andtab",
		"":                                "",
		strings.Repeat("x", chatWidth+10): strings.Repeat("x", chatWidth-1) + "…",
	} {
		if got := chatText(in); got != want {
			t.Errorf("chatText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChatCornerShowsStatus(t *testing.T) {
	m, ran := chatModel(t, "2 mentions\n", nil)
	m = read(t, m)
	if got := render(m.chatCells()); !strings.Contains(got, "2 mentions") {
		t.Errorf("the corner shows %q", got)
	}
	if len(*ran) == 0 || (*ran)[0] != "chat unread" {
		t.Errorf("ran %q, want the status command", *ran)
	}
	m.width = 80
	got := m.withCorners(" tokens")
	if !strings.HasSuffix(strings.TrimRight(got, " "), "2 mentions") || lipgloss.Width(got) != m.width-1 {
		t.Errorf("the bottom line is %q", got)
	}
}

func TestChatCornerHidden(t *testing.T) {
	m, _ := chatModel(t, "", nil)
	m = read(t, m)
	if got := m.chatCells(); got != nil {
		t.Errorf("nothing unread, the corner shows %q", render(got))
	}
	m.chat = chatCorner{text: "2 mentions"}
	if got := m.withCorners(" tokens"); got != " tokens" {
		t.Errorf("chat off, the bottom line is %q", got)
	}
}

func TestChatCornerFails(t *testing.T) {
	m, _ := chatModel(t, "", errors.New("no token"))
	m = read(t, m)
	if got := render(m.chatCells()); !strings.Contains(got, "?") {
		t.Errorf("a failing status command shows %q", got)
	}
	m, cmd, took := m.chatKey("@")
	if !took || cmd == nil || !strings.Contains(m.notice, "no token") {
		t.Errorf("@ took %v, notice %q", took, m.notice)
	}
}

func TestChatBesideMusic(t *testing.T) {
	m, _ := musicModel(t, song)
	m.chat.Chat, m.chat.text = Chat{Status: "chat unread"}, "2 mentions"
	m.width, m.mouseOn = 160, true
	got := strings.TrimRight(escapes.ReplaceAllString(m.withCorners(" tokens"), ""), " ")
	if !strings.Contains(got, "2 mentions") || !strings.HasSuffix(got, m.buttons()) {
		t.Errorf("the bottom line is %q, want the chat then the player", got)
	}
}

func TestChatReadsOneAtATime(t *testing.T) {
	m, _ := chatModel(t, "1 mention", nil)
	m, first, _ := m.chatUpdate(chatPollMsg{})
	if !m.chat.reading || first == nil {
		t.Fatal("the first poll did not read")
	}
	if m.readChat() != nil {
		t.Error("a second read started while the first is on its way")
	}
	m, _, _ = m.chatUpdate(chatMsg{text: "1 mention"})
	if m.chat.reading || m.chat.text != "1 mention" {
		t.Errorf("reading %v, text %q", m.chat.reading, m.chat.text)
	}
}

func TestChatKey(t *testing.T) {
	m := newModel(client.New("http://127.0.0.1:1"))
	if _, _, took := m.chatKey("@"); took {
		t.Error("@ took the key with no chat in the config")
	}
	m.chat.Chat = Chat{Status: "chat unread"}
	m, cmd, took := m.chatKey("@")
	if !took || cmd != nil || !strings.Contains(m.notice, "chat_open") {
		t.Errorf("no chat_open: took %v, notice %q", took, m.notice)
	}
	m.chat.Open = "chat tui"
	if _, cmd, took := m.chatKey("@"); !took || cmd == nil {
		t.Error("@ did not open the chat")
	}
	if _, _, took := m.chatKey("x"); took {
		t.Error("the chat took another key")
	}
}

func TestChatBackRereads(t *testing.T) {
	m, ran := chatModel(t, "", nil)
	m, cmd, took := m.chatUpdate(chatDoneMsg{})
	if !took || cmd == nil || !m.chat.reading {
		t.Fatal("back from the chat, the corner was not read again")
	}
	m.chatCmdResult(t)
	if len(*ran) != 1 {
		t.Errorf("ran %q", *ran)
	}
}
