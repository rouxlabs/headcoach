package keys

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Action is something a key does, by the name the config gives it.
type Action string

// The actions of the board.
const (
	Down           Action = "down"
	Up             Action = "up"
	Top            Action = "top"
	Bottom         Action = "bottom"
	PageDown       Action = "page_down"
	PageUp         Action = "page_up"
	HalfPageDown   Action = "half_page_down"
	HalfPageUp     Action = "half_page_up"
	Attach         Action = "attach"
	Detach         Action = "detach"
	Recent         Action = "recent"
	RecentAnywhere Action = "recent_anywhere"
	LastTask       Action = "last_task"
	Open           Action = "open"
	Reply          Action = "reply"
	Ask            Action = "ask"
	Rename         Action = "rename"
	Move           Action = "move"
	Park           Action = "park"
	Adopt          Action = "adopt"
	Start          Action = "start"
	New            Action = "new"
	Copy           Action = "copy"
	Delete         Action = "delete"
	DeleteLater    Action = "delete_later"
	Select         Action = "select"
	Tick           Action = "tick"
	Filter         Action = "filter"
	Clear          Action = "clear"
	PreviousTab    Action = "previous_tab"
	NextTab        Action = "next_tab"
	Command        Action = "command"
	Update         Action = "update"
	Order          Action = "order"
	Pin            Action = "pin"
	Hide           Action = "hide"
	ShowDone       Action = "show_done"
	Schedules      Action = "schedules"
	Review         Action = "review"
	Team           Action = "team"
	Columns        Action = "columns"
	PreviousTrack  Action = "previous_track"
	PlayPause      Action = "play_pause"
	NextTrack      Action = "next_track"
	Help           Action = "help"
	Quit           Action = "quit"
	QuitAnywhere   Action = "quit_anywhere"
	Back           Action = "back"
	Choose         Action = "choose"
	NextTask       Action = "next_task"
	PreviousTask   Action = "previous_task"
	NextLink       Action = "next_link"
	PreviousLink   Action = "previous_link"
	Yes            Action = "yes"
	No             Action = "no"
	EndSessions    Action = "end_sessions"
	Pause          Action = "pause"
	CatchUp        Action = "catch_up"
	RunNow         Action = "run_now"
	OpenChange     Action = "open_change"
	MoveDown       Action = "move_down"
	MoveUp         Action = "move_up"
	Reset          Action = "reset"
)

// View is a place where keys are read: in one view, a key does one thing.
type View string

// The views, as an error about two actions with the same key names them.
const (
	OnTable     View = "the table"
	OnPlugin    View = "the tab of a plugin"
	OnSelect    View = "select mode"
	OnTask      View = "an open task"
	OnLink      View = "an open task, on a task id"
	OnPick      View = "a list to pick from"
	OnQuestion  View = "a y/n question"
	OnSchedules View = "the schedules"
	OnReview    View = "the review queue"
	OnTeam      View = "the coordinator view"
	OnColumns   View = "the columns"
	OnWaiting   View = "the wait for an answer"
	OnRecent    View = "the recent tasks"
	InSession   View = "a session"
)

var (
	boards = []View{OnTable, OnPlugin, OnSelect, OnTask, OnLink, OnPick, OnQuestion, OnSchedules, OnReview, OnTeam,
		OnColumns, OnWaiting, OnRecent}
	lists = []View{OnTable, OnTask, OnSchedules, OnReview, OnTeam, OnColumns}
)

// Binding is an action, its default keys, what it does and the views it does it in.
type Binding struct {
	Action Action
	Keys   []Key
	Does   string
	views  []View
}

// Bindings are the actions, in the order they are listed.
var Bindings = []Binding{
	{Down, []Key{"j", "down"}, "move the cursor down", append([]View{OnSelect, OnPick, OnRecent}, lists...)},
	{Up, []Key{"k", "up"}, "move the cursor up", append([]View{OnSelect, OnPick, OnRecent}, lists...)},
	{Top, []Key{"g", "home"}, "go to the top", lists},
	{Bottom, []Key{"G", "end"}, "go to the bottom", lists},
	{PageDown, []Key{"pgdown", "space"}, "move a page down", []View{OnTable, OnTask}},
	{PageUp, []Key{"pgup"}, "move a page up", []View{OnTable, OnTask}},
	{HalfPageDown, []Key{"d", "ctrl-d"}, "move half a page down in an open task", []View{OnTask}},
	{HalfPageUp, []Key{"u", "ctrl-u"}, "move half a page up in an open task", []View{OnTask}},
	{Attach, []Key{"a"}, "enter the session, or the plugin", []View{OnTable, OnPlugin, OnRecent}},
	{Detach, []Key{"ctrl-]"}, "leave the session, or the plugin", []View{InSession}},
	{Recent, []Key{"tab"}, "recent tasks, from the table or the tab of a plugin", []View{OnTable, OnPlugin}},
	{RecentAnywhere, []Key{`ctrl-\`}, "recent tasks, from every view and from a session", append([]View{InSession}, boards...)},
	{LastTask, []Key{"ctrl-^", ctrlTab}, "from a session, go straight back to the last task", []View{InSession}},
	{Open, []Key{"enter"}, "open the task: details, history, log; in the other views, show it on the board", []View{OnTable, OnPlugin, OnSchedules, OnReview, OnTeam}},
	{Reply, []Key{"r"}, "reply to the session", []View{OnTable}},
	{Ask, []Key{"q"}, "ask about the session", []View{OnTable}},
	{Rename, []Key{"t"}, "rename the task", []View{OnTable}},
	{Move, []Key{"m"}, "move the task to another state", []View{OnTable, OnSelect}},
	{Park, []Key{"p"}, "park the task", []View{OnTable, OnSelect}},
	{Adopt, []Key{"A"}, "adopt a session from your own tmux", []View{OnTable}},
	{Start, []Key{"s"}, "start or resume the session", []View{OnTable}},
	{New, []Key{"n"}, "new task, or new schedule", []View{OnTable, OnSchedules}},
	{Copy, []Key{"c"}, "new task in the folder of this one", []View{OnTable}},
	{Delete, []Key{"x"}, "delete the task, or the schedule", []View{OnTable, OnSelect, OnSchedules}},
	{DeleteLater, []Key{"X"}, "delete the task in 10 minutes, or keep it", []View{OnTable}},
	{Select, []Key{"v"}, "select mode", []View{OnTable}},
	{Tick, []Key{"space"}, "tick a task in select mode, show or hide a column", []View{OnSelect, OnColumns}},
	{Filter, []Key{"/"}, "filter the tasks", []View{OnTable}},
	{Clear, []Key{"esc"}, "clear the filter, leave select mode, stop picking task ids", []View{OnTable, OnSelect, OnLink}},
	{PreviousTab, []Key{"["}, "previous tab", []View{OnTable, OnPlugin}},
	{NextTab, []Key{"]"}, "next tab", []View{OnTable, OnPlugin}},
	{Command, []Key{":"}, "command line", []View{OnTable}},
	{Update, []Key{"u"}, "install the latest release", []View{OnTable}},
	{Order, []Key{"o"}, "change the order of the tasks", []View{OnTable}},
	{Pin, []Key{"P"}, "pin or unpin the task", []View{OnTable}},
	{Hide, []Key{"h"}, "hide a done task, or show it again", []View{OnTable, OnSelect}},
	{ShowDone, []Key{"d"}, "show or hide the hidden done tasks", []View{OnTable}},
	{Schedules, []Key{"S"}, "schedules", []View{OnTable}},
	{Review, []Key{"R"}, "review queue", []View{OnTable}},
	{Team, []Key{"w"}, "coordinator view, and back", []View{OnTable, OnTeam}},
	{Columns, []Key{"C"}, "columns, and back", []View{OnTable, OnColumns}},
	{PreviousTrack, []Key{"<"}, "previous track", []View{OnTable, OnPlugin}},
	{PlayPause, []Key{"="}, "play or pause", []View{OnTable, OnPlugin}},
	{NextTrack, []Key{">"}, "next track", []View{OnTable, OnPlugin}},
	{Help, []Key{"?"}, "help", []View{OnTable, OnPlugin, OnSchedules, OnReview, OnTeam, OnColumns}},
	{Quit, []Key{"Q"}, "quit the board", []View{OnTable, OnPlugin, OnSchedules, OnReview, OnTeam, OnColumns}},
	{QuitAnywhere, []Key{"ctrl-q"}, "quit the board from every view, but a session or a plugin", boards},
	{Back, []Key{"esc", "q"}, "close a view, a list or a question", []View{OnTask, OnPick, OnQuestion, OnSchedules, OnReview, OnTeam, OnColumns, OnWaiting, OnRecent}},
	{Choose, []Key{"enter"}, "take what is under the cursor of a list, or the task id picked", []View{OnPick, OnRecent, OnLink}},
	{NextTask, []Key{"tab", "ctrl-n"}, "next recent task", []View{OnRecent}},
	{PreviousTask, []Key{"shift-tab", "ctrl-p"}, "previous recent task", []View{OnRecent}},
	{NextLink, []Key{"tab"}, "pick the next task id in an open task", []View{OnTask, OnLink}},
	{PreviousLink, []Key{"shift-tab"}, "pick the previous task id in an open task", []View{OnTask, OnLink}},
	{Yes, []Key{"y"}, "yes to a question", []View{OnQuestion}},
	{No, []Key{"n"}, "no to a question", []View{OnQuestion}},
	{EndSessions, []Key{"k"}, "yes to a delete, and end the sessions too", []View{OnQuestion}},
	{Pause, []Key{"space", "p"}, "pause or resume a schedule", []View{OnSchedules}},
	{CatchUp, []Key{"c"}, "catch-up of a schedule on or off", []View{OnSchedules}},
	{RunNow, []Key{"r"}, "run a schedule now", []View{OnSchedules}},
	{OpenChange, []Key{"o"}, "open the change of a task in the review queue", []View{OnReview}},
	{MoveDown, []Key{"J", "shift-down"}, "move a column down", []View{OnColumns}},
	{MoveUp, []Key{"K", "shift-up"}, "move a column up", []View{OnColumns}},
	{Reset, []Key{"r"}, "back to the default columns", []View{OnColumns}},
}

// alias are the actions that do in a view what another one does there: the two may share a key.
var alias = map[View]map[Action]Action{
	OnPlugin:  {Open: Attach},
	OnRecent:  {Attach: Choose, NextTask: Down, PreviousTask: Up, RecentAnywhere: Back},
	OnTeam:    {Team: Back},
	OnColumns: {Columns: Back},
}

// in is what an action does in a view: itself, or the action it stands for there.
func in(v View, a Action) Action {
	if other, ok := alias[v][a]; ok {
		return other
	}
	return a
}

var defaults = func() map[Action][]Key {
	out := map[Action][]Key{}
	for _, b := range Bindings {
		out[b.Action] = b.Keys
	}
	return out
}()

// anywhere are the actions whose keys are taken from a session, or while a line is typed: a key that is
// text cannot be one.
var anywhere = []Action{Detach, RecentAnywhere, LastTask, QuitAnywhere}

// needed are the actions that lead out of somewhere: they always have a key.
var needed = []Action{Detach, Back, Clear}

// Map says which keys do what. The zero value has the default keys.
type Map struct {
	set map[Action][]Key // the actions the config names
}

// Error is a mistake about the keys of an action of the config.
type Error struct {
	Action string // as the config names it
	reason string
}

func (e *Error) Error() string { return e.reason }

// Mistake is an Error about an action.
func Mistake(a Action, format string, args ...any) error {
	return &Error{string(a), fmt.Sprintf(format, args...)}
}

// Read is the map of a config: the names of keys by the name of an action, no name for no key. An action
// it does not name keeps its default keys.
func Read(config map[string][]string) (Map, error) {
	m := Map{set: map[Action][]Key{}}
	for _, name := range slices.Sorted(maps.Keys(config)) {
		a := Action(name)
		fail := func(format string, args ...any) (Map, error) {
			return Map{}, Mistake(a, format, args...)
		}
		if _, ok := defaults[a]; !ok {
			return fail("%q is not an action: hc config keys lists them", name)
		}
		ks := []Key{}
		for _, text := range config[name] {
			k, err := Parse(text)
			switch {
			case err != nil:
				return fail("%s: %v", name, err)
			case slices.Contains(anywhere, a) && !k.Chord() && !(a == LastTask && k == ctrlTab):
				return fail("%s cannot have the key %q, which a session or a line being typed needs: f1 to f12, or ctrl- and a letter", name, text)
			case k == ctrlTab && a != LastTask:
				return fail("%s cannot have the key %q: the board cannot tell it from tab", name, text)
			case !has(ks, k):
				ks = append(ks, k)
			}
		}
		if len(ks) == 0 && slices.Contains(needed, a) {
			return fail("%s needs a key: nothing else leads back", name)
		}
		m.set[a] = ks
	}
	return m, m.conflict()
}

// conflict finds a key that does two things in one view.
func (m Map) conflict() error {
	type place struct {
		view View
		key  Key
	}
	taken := map[place]Action{}
	for _, b := range Bindings {
		for _, k := range m.Of(b.Action) {
			for _, v := range b.views {
				first, ok := taken[place{v, k}]
				if !ok {
					taken[place{v, k}] = b.Action
					continue
				}
				if in(v, first) == in(v, b.Action) {
					continue
				}
				// Told where the config names it: the default keys never collide.
				named, other := b.Action, first
				if _, ok := m.set[named]; !ok {
					named, other = first, b.Action
				}
				return Mistake(named, "%q is the key of both %s and %s in %s: give one of them another key", k, named, other, v)
			}
		}
	}
	return nil
}

// Of are the keys of an action.
func (m Map) Of(a Action) []Key {
	if ks, ok := m.set[a]; ok {
		return ks
	}
	return defaults[a]
}

// Owner is the action the config gives a key to, empty when it gives it to none.
func (m Map) Owner(k Key) Action {
	for _, b := range Bindings {
		if ks, ok := m.set[b.Action]; ok && has(ks, k) {
			return b.Action
		}
	}
	return ""
}

// Is is whether a key does an action.
func (m Map) Is(a Action, k Key) bool { return has(m.Of(a), k) }

// Do is what a key does in a view, empty for nothing.
func (m Map) Do(v View, k Key) Action {
	for _, b := range Bindings {
		if slices.Contains(b.views, v) && m.Is(b.Action, k) {
			return in(v, b.Action)
		}
	}
	return ""
}

// Label is the first key of an action as the board draws it, empty when it has none.
func (m Map) Label(a Action) string {
	if ks := m.Of(a); len(ks) > 0 {
		return ks[0].Label()
	}
	return ""
}

var slot = regexp.MustCompile(`\{([A-Za-z_]+)(\*?)\}`)

// Text puts the keys in a text about them: {attach} is the first key of attach, {back*} all of them,
// {Detach} the first one as a sentence names it. {arrows} says the arrows move the cursor too, after
// {down} and {up}.
func (m Map) Text(text string) string {
	return slot.ReplaceAllStringFunc(text, func(found string) string {
		part := slot.FindStringSubmatch(found)
		if part[1] == "arrows" {
			if d, u := m.Of(Down), m.Of(Up); has(d, "down") && has(u, "up") && d[0] != "down" && u[0] != "up" {
				return ", arrows"
			}
			return ""
		}
		a := Action(strings.ToLower(part[1]))
		if _, ok := defaults[a]; !ok {
			return found
		}
		ks := m.Of(a)
		switch {
		case len(ks) == 0:
			return "(no key)"
		case part[2] != "":
			return labels(ks)
		case unicode.IsUpper(rune(part[1][0])):
			return ks[0].Prose()
		}
		return ks[0].Label()
	})
}

// Sheet lays out a list of keys: on each line the keys, a tab and what they do, the lines after one
// starting with the tab. The keys get width cells. What has no key is left out.
func (m Map) Sheet(width int, text string) string {
	var out []string
	skip := false
	for _, line := range strings.Split(text, "\n") {
		head, does, row := strings.Cut(line, "\t")
		if !row {
			out, skip = append(out, m.Text(line)), false
			continue
		}
		if head != "" {
			skip = m.idle(head)
		}
		if !skip {
			out = append(out, fmt.Sprintf("%-*s%s", width, spaced(m.Text(head), width), m.Text(does)))
		}
	}
	return strings.Join(out, "\n")
}

// spaced ends a head too wide for its column with the spaces that part it from the text.
func spaced(head string, width int) string {
	if len([]rune(head)) >= width {
		return head + "  "
	}
	return head
}

// idle is whether a head names actions, none of which has a key.
func (m Map) idle(head string) bool {
	found := false
	for _, part := range slot.FindAllStringSubmatch(head, -1) {
		if _, ok := defaults[Action(strings.ToLower(part[1]))]; !ok {
			continue
		}
		if found = true; len(m.Of(Action(strings.ToLower(part[1])))) > 0 {
			return false
		}
	}
	return found
}
