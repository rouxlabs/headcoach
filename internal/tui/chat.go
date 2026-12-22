package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	chatPoll  = 30 * time.Second // between two runs of the status command
	chatWait  = 10 * time.Second // a stuck status command must not hold the corner
	chatWidth = 30               // the most cells the status takes on the bottom line
)

// Chat is the chat corner of the board: two shell commands from the config, so the board knows no
// chat service. Status prints a short line, such as "2 mentions", that shows at the bottom right;
// Open is a chat client the @ key runs in the terminal.
type Chat struct {
	Status string
	Open   string
}

// chatCorner is the state of the chat corner.
type chatCorner struct {
	Chat
	text    string // the first line the status command printed, cleaned
	err     error  // why the last run of the status command failed, told on @
	reading bool   // a run of the status command is on its way: one at a time
}

type (
	// chatPollMsg asks for the next run of the status command.
	chatPollMsg struct{}
	// chatMsg carries what the status command printed.
	chatMsg struct {
		text string
		err  error
	}
	// chatDoneMsg says the chat client has left, and the terminal is the board's again.
	chatDoneMsg struct{ err error }
)

// runChat runs a shell command and returns what it printed. Tests replace it.
var runChat = func(ctx context.Context, command string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Stdin = nil
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		err = errors.New(strings.TrimSpace(firstLine(string(exit.Stderr))))
	}
	return out, err
}

func nextChatPoll() tea.Cmd {
	return tea.Tick(chatPoll, func(time.Time) tea.Msg { return chatPollMsg{} })
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// chatText is the first line a status command printed, without its escapes and control characters,
// cut to fit the corner: the command's output is not the board's to draw as it is.
func chatText(out string) string {
	line := escapes.ReplaceAllString(firstLine(out), "")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
	return clipEnd(strings.TrimSpace(line), chatWidth)
}

func (m *model) readChat() tea.Cmd {
	if m.chat.Status == "" || m.chat.reading {
		return nil
	}
	m.chat.reading = true
	command := m.chat.Status
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), chatWait)
		defer cancel()
		out, err := runChat(ctx, command)
		if err != nil {
			return chatMsg{err: err}
		}
		return chatMsg{text: chatText(string(out))}
	}
}

// chatUpdate handles the messages of the chat corner; took is false for any other message.
func (m model) chatUpdate(msg tea.Msg) (_ model, _ tea.Cmd, took bool) {
	switch msg := msg.(type) {
	case chatPollMsg:
		read := m.readChat()
		return m, tea.Batch(read, nextChatPoll()), true
	case chatMsg:
		m.chat.reading = false
		m.chat.err = msg.err
		if msg.err == nil {
			m.chat.text = msg.text
		}
		return m, nil, true
	case chatDoneMsg:
		if msg.err != nil {
			m.say("The chat left with an error: "+msg.err.Error(), true)
		}
		// Reading the chat changed what is unread: the corner says so at once, not at the next poll.
		read := m.readChat()
		return m, tea.Batch(read, m.takeMouse()), true
	}
	return m, nil, false
}

// chatKey opens the chat client on @, and gives it the terminal until it leaves.
func (m model) chatKey(key string) (_ model, _ tea.Cmd, took bool) {
	if key != "@" || m.chat.Status == "" && m.chat.Open == "" {
		return m, nil, false
	}
	if m.chat.Open == "" {
		m.say("Set chat_open in the config to open a chat here", true)
		return m, nil, true
	}
	if m.chat.err != nil {
		m.say("chat_status failed: "+m.chat.err.Error(), true)
	}
	cmd := exec.Command("/bin/sh", "-c", m.chat.Open)
	cmd.Env = os.Environ()
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return chatDoneMsg{err} }), true
}

// chatCells is the chat corner: what the status command printed, or a ? once it fails; nil when it
// printed nothing.
func (m model) chatCells() []cell {
	switch {
	case m.chat.Status == "":
		return nil
	case m.chat.err != nil:
		return []cell{c("@ ?", dim)}
	case m.chat.text == "":
		return nil
	}
	return []cell{c("@ ", dim), c(m.chat.text, accent)}
}

// withCorners puts the corners on the right of a bottom line, when there is room for them: the chat,
// then the track Spotify plays.
func (m model) withCorners(line string) string {
	room := m.width - lipgloss.Width(line) - 3
	var right []cell
	if chat := m.chatCells(); chat != nil && lipgloss.Width(render(chat)) <= room {
		right = chat
		room -= lipgloss.Width(render(chat)) + 2
	}
	if music := m.nowPlaying(room); music != nil {
		if right != nil {
			right = append(right, c("  ", plain))
		}
		right = append(right, music...)
	}
	if right == nil {
		return line
	}
	text := render(right)
	return line + strings.Repeat(" ", max(2, m.width-1-lipgloss.Width(line)-lipgloss.Width(text))) + text
}
