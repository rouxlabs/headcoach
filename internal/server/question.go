package server

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rouxlabs/headcoach/internal/board"
	"github.com/rouxlabs/headcoach/internal/store"
)

// The dialog of an AskUserQuestion call, as Claude Code 2.1 draws it at the bottom of its terminal:
//
//	←  ☐ Color  ☐ Fruits  ✔ Submit  →     a tab per question, then the review; a lone question has no arrows
//
//	Which color do you like?              a long question is drawn as a quote, its lines after "│ "
//
//	❯ 1. Red                              the cursor; the digit of an option picks it and goes on
//	     warm
//	  4. Type something.                  what you type there is your own answer, drawn in its place
//	─────
//	  5. Chat about this                  declines the whole dialog: never pressed
//
// A multi-select question draws its options as "[ ] Apple" and "[✔] Apple": a digit, Space or Enter toggles
// one, and Enter on the unnumbered "Submit" row under the free text goes on. Typing in the free text option
// checks it. After the last question of a dialog with several, or with a multi-select one, comes a review
// whose "1. Submit answers" sends them all, unless it warns that some questions are unanswered. The review
// lists the options of a multi-select question in the order they were checked, your own answer last.
//
// A pane too short for the options scrolls them: the rows that fit show, the cursor's always among them,
// with "↑" or "↓" in the cursor's column of the first or last one when more are above or below it. Chat
// about this stays in sight, and so does Submit. A pane shorter still cuts the top of the dialog, the
// tabs first, and says so under it: "↑ 1 more line". A digit still picks or toggles an option out of
// sight, but nothing on the screen shows it did: the asker goes to such an option with the arrows.

var (
	rowRe       = regexp.MustCompile(`^\s*([❯↑↓])?\s*([1-9])\.\s(.*)$`)
	submitRowRe = regexp.MustCompile(`^\s*([❯↑↓])?\s*Submit$`)
	moreRe      = regexp.MustCompile(`^\s*[↑↓] \d+ more lines?$`)
	boxRe       = regexp.MustCompile(`^\[(✔| )\] (.*)$`)
	reviewRe    = regexp.MustCompile(`^\s*Review your answers$`)
	sendAllRe   = regexp.MustCompile(`^\s*(❯)?\s*1\.\s+Submit answers$`)
	cancelRe    = regexp.MustCompile(`^\s*(❯)?\s*2\.\s+Cancel$`)
	askedRe     = regexp.MustCompile(`^\s*(?:│\s*)?● (.*)$`) // a long question is quoted there too
	answeredRe  = regexp.MustCompile(`^\s*(?:│\s*)?→ (.*)$`)
)

const (
	freeText = "Type something"
	noRow    = -1 // the cursor of a dialog that shows none
	submit   = 0  // the number of the Submit row of a multi-select question
)

// dialogRow is a row of a question the cursor can be on: an option, the free text option, the Submit row
// of a multi-select question, whose number is 0, or Chat about this.
type dialogRow struct {
	number  int
	text    string // its label, or the text typed in the free text option
	box     bool   // drawn with a checkbox: a multi-select question
	checked bool
	mark    string // what its cursor column shows: "❯", "↑" or "↓" when the list scrolls, or nothing
}

// reviewed is a question of the review and the answer it would send, each on one line.
type reviewed struct {
	question, answer string
}

// dialog is what the terminal shows of an AskUserQuestion dialog: a question, or the review.
type dialog struct {
	review     bool
	unanswered bool
	answers    []reviewed // what the review would send
	question   string
	rows       []dialogRow // those in sight, in the order the cursor goes through them
	cursor     int         // the number of the row the cursor is on, noRow for none
}

// parseDialog reads the dialog at the bottom of a screen, nil when there is none. A dialog answered
// already is drawn as text in the conversation, without its rows.
func parseDialog(screen string) *dialog {
	lines := strings.Split(screen, "\n")
	chat, review := -1, -1
	for i := len(lines) - 1; i >= 0 && chat < 0 && review < 0; i-- {
		if chatRe.MatchString(lines[i]) {
			chat = i
		} else if reviewRe.MatchString(lines[i]) {
			review = i
		}
	}
	if review >= 0 {
		return parseReview(lines[review+1:])
	}
	if chat < 0 {
		return nil
	}
	// The question starts under the tabs, or, when a short pane cut them, at the first line in sight of
	// the block of lines above the rows.
	top := -1
	for i := chat - 1; i >= max(0, chat-40) && top < 0; i-- {
		if strings.ContainsAny(lines[i], "☐☒") {
			top = i
		}
	}
	if top < 0 {
		i := chat - 1
		for i >= 0 && strings.TrimSpace(lines[i]) != "" {
			i-- // the rows, and the rule above Chat about this
		}
		for i >= 0 && strings.TrimSpace(lines[i]) == "" {
			i--
		}
		for i >= 0 && strings.TrimSpace(lines[i]) != "" && !strings.Contains(lines[i], "───") && !moreRe.MatchString(lines[i]) {
			i--
		}
		top = i
	}
	d := &dialog{cursor: noRow}
	var question []string
	for _, line := range lines[top+1 : chat+1] {
		m := rowRe.FindStringSubmatch(line)
		s := submitRowRe.FindStringSubmatch(line)
		switch {
		case m == nil && s == nil && len(d.rows) == 0:
			question = append(question, strings.TrimPrefix(strings.TrimSpace(line), "│"))
		case m != nil:
			n, _ := strconv.Atoi(m[2])
			row := dialogRow{number: n, text: strings.TrimSpace(m[3]), mark: m[1]}
			if b := boxRe.FindStringSubmatch(row.text); b != nil {
				row.box, row.checked, row.text = true, b[1] == "✔", strings.TrimSpace(b[2])
			}
			d.rows = append(d.rows, row)
		case s != nil:
			m = s
			d.rows = append(d.rows, dialogRow{number: submit, text: "Submit", mark: s[1]})
		}
		if m != nil && m[1] == "❯" {
			d.cursor = d.rows[len(d.rows)-1].number
		}
	}
	d.question = squeezed(strings.Join(question, " "))
	return d
}

// parseReview reads the review from the line under its title: what it would send, and its two rows.
func parseReview(lines []string) *dialog {
	d := &dialog{review: true, cursor: noRow}
	into := (*string)(nil) // the question or the answer a wrapped line goes on
	for _, line := range lines {
		if strings.Contains(line, "Some questions are unanswered") {
			d.unanswered = true
		}
		row := sendAllRe.MatchString(line) || cancelRe.MatchString(line)
		switch m, a := askedRe.FindStringSubmatch(line), answeredRe.FindStringSubmatch(line); {
		case len(d.rows) > 0, row, moreRe.MatchString(line):
		case m != nil:
			d.answers = append(d.answers, reviewed{question: m[1]})
			into = &d.answers[len(d.answers)-1].question
		case a != nil && len(d.answers) > 0:
			into = &d.answers[len(d.answers)-1].answer
			*into = a[1]
		case strings.TrimSpace(line) == "":
			into = nil
		case into != nil:
			*into += " " + strings.TrimPrefix(strings.TrimSpace(line), "│")
		}
		for number, re := range []*regexp.Regexp{sendAllRe, cancelRe} {
			if m := re.FindStringSubmatch(line); m != nil {
				d.rows = append(d.rows, dialogRow{number: number + 1, text: strings.TrimSpace(line)})
				if m[1] != "" {
					d.cursor = number + 1
				}
			}
		}
	}
	if len(d.rows) == 0 || d.rows[0].number != 1 {
		return nil
	}
	for i := range d.answers {
		d.answers[i] = reviewed{squeezed(d.answers[i].question), squeezed(d.answers[i].answer)}
	}
	return d
}

// shows tells whether the dialog shows that question.
func (d *dialog) shows(q store.Question) bool {
	return d != nil && !d.review && d.question == squeezed(q.Question)
}

// at returns the row with that number when it is in sight, nil otherwise.
func (d *dialog) at(number int) *dialogRow {
	if d == nil {
		return nil
	}
	for i := range d.rows {
		if d.rows[i].number == number {
			return &d.rows[i]
		}
	}
	return nil
}

// place is where a row comes in the order the cursor goes through them: the options, the free text
// option, Submit for a multi-select question, Chat about this.
func place(q store.Question, number int) int {
	n := len(q.Options)
	switch {
	case number == submit:
		return n + 1
	case number == n+2 && q.MultiSelect:
		return n + 2
	case number == n+2:
		return n + 1
	}
	return number - 1
}

// fits tells whether the rows in sight are those of the question: each option under its number, the
// free text option, and Chat about this under the number after it; for a multi-select question,
// checkboxes and the Submit row. Rows a short pane scrolled away are not checked.
func (d *dialog) fits(q store.Question) bool {
	n, options := len(q.Options), 0
	chat := d.at(n + 2)
	if chat == nil || chat.text != "Chat about this" {
		return false
	}
	for _, row := range d.rows {
		switch {
		case row.number == submit:
			if !q.MultiSelect {
				return false
			}
		case row.number <= n:
			label, want := strings.TrimSuffix(row.text, " ✔"), squeezed(q.Options[row.number-1].Label)
			if row.box != q.MultiSelect || label != want && (len(label) < 12 || !strings.HasPrefix(want, label)) {
				return false
			}
			options++
		case row.number == n+1:
			if row.box != q.MultiSelect {
				return false
			}
		case row.number != n+2:
			return false
		}
	}
	if options == 0 {
		return false
	}
	// Options out of sight are scrolled away: the row on their side says so, unless the cursor hides it.
	var list []dialogRow
	for _, row := range d.rows {
		if row.number >= 1 && row.number <= n+1 {
			list = append(list, row)
		}
	}
	for i := range list {
		if i > 0 && list[i].number != list[i-1].number+1 {
			return false
		}
	}
	first, last := list[0], list[len(list)-1]
	return (first.number == 1 || first.mark == "↑" || first.mark == "❯") &&
		(last.number == n+1 || last.mark == "↓" || last.mark == "❯")
}

// typed tells whether the free text option of a question holds text, and whether that text is the one
// given. Both are false while the option is out of sight.
func (d *dialog) typed(q store.Question, text string) (bool, bool) {
	row := d.at(len(q.Options) + 1)
	if row == nil || strings.TrimSuffix(row.text, ".") == freeText {
		return false, false
	}
	// A long answer wraps: its row shows how it starts.
	shown, want := squeezed(row.text), squeezed(text)
	return true, shown == want || len(shown) >= 40 && strings.HasPrefix(want, shown)
}

// pick is the answer to one question: the options picked, by index, and the text of your own answer.
type pick struct {
	options []int
	text    string
}

// asker answers a dialog in a terminal: it presses keys, then reads the terminal back before it goes on.
type asker struct {
	s       *Server
	sess    *store.Session
	pressed []string // what was sent, for the record of a dialog left half answered
}

// answerTries is how many times the asker reads the terminal for the change a key should make, each after
// the server's answerWait.
const answerTries = 20

func (a *asker) press(keys ...string) error {
	a.pressed = append(a.pressed, keys...)
	var err error
	if a.sess.Pane == "" {
		err = a.s.Herdr.SendKeys(a.sess.HerdrPane, keys, a.sess.HerdrSocket)
	} else {
		err = a.s.tmux.SendKeys(a.sess.Pane, keys, a.sess.Socket)
	}
	if err != nil {
		return fail(502, "the keys could not be sent: %v", err)
	}
	return nil
}

func (a *asker) typeText(text string) error {
	a.pressed = append(a.pressed, strconv.Quote(text))
	if err := a.s.tmux.TypeText(a.sess.Pane, text, a.sess.Socket); err != nil {
		return fail(502, "tmux could not type the answer: %v", err)
	}
	return nil
}

// wait reads the terminal until it shows what ok looks for, and returns the dialog it shows last.
func (a *asker) wait(ok func(*dialog) bool) (*dialog, bool) {
	var d *dialog
	for range answerTries {
		time.Sleep(a.s.answerWait)
		screen := a.s.screenText(a.sess)
		if screen == "" {
			continue
		}
		if d = parseDialog(screen); ok(d) {
			return d, true
		}
	}
	return d, false
}

// stuck is the error of a dialog that did not change as a key should have changed it.
func stuck(what string) error {
	return fail(409, "The terminal did not show %s: nothing more was sent. Answer the rest in the terminal.", what)
}

// rowName names a row of a question for an error.
func rowName(q store.Question, number int) string {
	switch n := len(q.Options); {
	case number == submit:
		return "Submit"
	case number >= 1 && number <= n:
		return strconv.Quote(q.Options[number-1].Label)
	case number == n+1:
		return "the free text option"
	}
	return "the row it should move to"
}

// moveTo moves the cursor of a question to a row with the arrows, from where it is, and waits until it
// shows there: a row scrolled out of sight comes into it.
func (a *asker) moveTo(d *dialog, q store.Question, number int) (*dialog, error) {
	if d.cursor == noRow {
		return d, stuck("the cursor")
	}
	if d.cursor == number {
		return d, nil
	}
	key, n := "Down", place(q, number)-place(q, d.cursor)
	if n < 0 {
		key, n = "Up", -n
	}
	if err := a.press(slices.Repeat([]string{key}, n)...); err != nil {
		return d, err
	}
	return a.waitCursor(q, number)
}

// waitCursor waits until the question shows its cursor on a row.
func (a *asker) waitCursor(q store.Question, number int) (*dialog, error) {
	d, ok := a.wait(func(d *dialog) bool { return d.shows(q) && d.fits(q) && d.cursor == number && d.at(number) != nil })
	if !ok {
		return d, stuck("the cursor on " + rowName(q, number))
	}
	return d, nil
}

// one answers the question the dialog shows, up to the key that moves on from it. A digit picks an option
// in sight; one out of sight, or one under a cursor on the free text option, where the digit would be
// typed, is reached with the arrows.
func (a *asker) one(d *dialog, q store.Question, p pick) error {
	if !d.fits(q) {
		return fail(409, "The terminal shows other options for %q than the agent asked: answer it in the terminal.", q.Question)
	}
	n := len(q.Options)
	free := n + 1
	var err error
	// What was typed in the terminal is neither added to nor dropped: the board cannot clear it.
	held := func() error {
		row := d.at(free)
		typed, same := d.typed(q, p.text)
		done := p.text != "" && same && (!q.MultiSelect || row != nil && row.checked)
		if typed && !done && (p.text != "" || q.MultiSelect && row.checked) {
			return fail(409, "The free text option of %q holds an answer already: answer it in the terminal.", q.Question)
		}
		return nil
	}
	if err := held(); err != nil {
		return err
	}
	if !q.MultiSelect {
		if p.text == "" {
			number := p.options[0] + 1
			if d.at(number) != nil && d.cursor != free {
				return a.press(strconv.Itoa(number))
			}
			if d, err = a.moveTo(d, q, number); err != nil {
				return err
			}
			return a.press("Enter")
		}
		// On the free text option its digit would be typed in the answer; anywhere else, it moves there.
		if d.cursor != free && d.at(free) != nil {
			if err := a.press(strconv.Itoa(free)); err != nil {
				return err
			}
			if d, err = a.waitCursor(q, free); err != nil {
				return err
			}
		} else if d, err = a.moveTo(d, q, free); err != nil {
			return err
		}
		if err := held(); err != nil {
			return err
		}
		if _, same := d.typed(q, p.text); !same {
			if err := a.typeAnswer(q, p.text); err != nil {
				return err
			}
		}
		return a.press("Enter")
	}
	want := func(i int) bool { return slices.Contains(p.options, i) }
	// The options in sight first, with their digits, from a row a digit is not typed in.
	var toggle []string
	for i := range n {
		if row := d.at(i + 1); row != nil && row.checked != want(i) {
			toggle = append(toggle, strconv.Itoa(i+1))
		}
	}
	if len(toggle) > 0 {
		if d.cursor == free {
			if d, err = a.moveTo(d, q, free-1); err != nil {
				return err
			}
		}
		shown := slices.Clone(d.rows)
		if err := a.press(toggle...); err != nil {
			return err
		}
		var ok bool
		d, ok = a.wait(func(d *dialog) bool {
			if !d.shows(q) || !d.fits(q) {
				return false
			}
			for _, row := range shown {
				if now := d.at(row.number); row.number >= 1 && row.number <= n && (now == nil || now.checked != want(row.number-1)) {
					return false
				}
			}
			return true
		})
		if !ok {
			return stuck("the options picked for " + strconv.Quote(q.Question))
		}
	}
	// Then those out of sight, one by one: the cursor brings each into sight, and Space toggles it.
	for i := range n {
		if d.at(i+1) != nil {
			continue
		}
		if d, err = a.moveTo(d, q, i+1); err != nil {
			return err
		}
		if d.at(i+1).checked == want(i) {
			continue
		}
		if err := a.press("Space"); err != nil {
			return err
		}
		var ok bool
		d, ok = a.wait(func(d *dialog) bool {
			return d.shows(q) && d.fits(q) && d.at(i+1) != nil && d.at(i+1).checked == want(i)
		})
		if !ok {
			return stuck("the options picked for " + strconv.Quote(q.Question))
		}
	}
	if row := d.at(free); p.text != "" && !(row != nil && row.checked && func() bool { _, same := d.typed(q, p.text); return same }()) {
		if d, err = a.moveTo(d, q, free); err != nil {
			return err
		}
		if err := held(); err != nil {
			return err
		}
		if _, same := d.typed(q, p.text); !same || !d.at(free).checked {
			if err := a.typeAnswer(q, p.text); err != nil {
				return err
			}
			if d, err = a.waitCursor(q, free); err != nil {
				return err
			}
		}
	}
	if d, err = a.moveTo(d, q, submit); err != nil {
		return err
	}
	if err := held(); err != nil {
		return err
	}
	return a.press("Enter")
}

// typeAnswer types your own answer in the free text option the cursor is on, and waits until it shows.
func (a *asker) typeAnswer(q store.Question, text string) error {
	if err := a.typeText(text); err != nil {
		return err
	}
	_, ok := a.wait(func(d *dialog) bool {
		if !d.shows(q) || !d.fits(q) {
			return false
		}
		_, same := d.typed(q, text)
		return same
	})
	if !ok {
		return stuck("your answer to " + strconv.Quote(q.Question))
	}
	return nil
}

// said is how the review shows the answer to a question: the options in their order, then your own.
func said(q store.Question, p pick) string {
	var chosen []string
	for i, option := range q.Options {
		if slices.Contains(p.options, i) {
			chosen = append(chosen, option.Label)
		}
	}
	if p.text != "" {
		chosen = append(chosen, p.text)
	}
	return squeezed(strings.Join(chosen, ", "))
}

// sameText tells whether the terminal shows a text: the whole of it, or the start of a long one it cut.
func sameText(shown, text string) bool {
	shown = strings.TrimSuffix(shown, "…")
	return shown == text || len(shown) >= 40 && strings.HasPrefix(text, shown)
}

// sameAnswer tells whether the review shows the answer picked. It lists the options of a multi-select
// question in the order they were checked, your own answer last.
func sameAnswer(shown string, q store.Question, p pick) bool {
	if sameText(shown, said(q, p)) {
		return true
	}
	rest := shown
	if p.text != "" {
		own := squeezed(p.text)
		if rest == own {
			rest = ""
		} else if rest = strings.TrimSuffix(rest, ", "+own); rest == shown {
			return false
		}
	}
	var labels []string
	for _, i := range p.options {
		labels = append(labels, squeezed(q.Options[i].Label))
	}
	// The longest label first: one can start another.
	slices.SortFunc(labels, func(a, b string) int { return len(b) - len(a) })
	for len(labels) > 0 {
		at := slices.IndexFunc(labels, func(l string) bool { return rest == l || strings.HasPrefix(rest, l+", ") })
		if at < 0 {
			return false
		}
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, labels[at]), ", ")
		labels = slices.Delete(labels, at, at+1)
	}
	return rest == ""
}

// confirms tells whether the review would send the answers picked, and no other: a question answered
// in the terminal before the board came to it can hold another answer.
func (d *dialog) confirms(questions []store.Question, picks []pick) bool {
	if len(d.answers) != len(questions) {
		return false
	}
	for i, q := range questions {
		if !sameText(d.answers[i].question, squeezed(q.Question)) || !sameAnswer(d.answers[i].answer, q, picks[i]) {
			return false
		}
	}
	return true
}

// answerAll answers the questions of a dialog from the one the terminal shows: those before it were
// answered there. Each answer waits for the next question, the review, or the end of the dialog. The
// review is sent only when it shows the answers picked, for every question.
func (a *asker) answerAll(questions []store.Question, picks []pick) error {
	screen := a.s.screenText(a.sess)
	if screen == "" {
		return fail(502, "The session's terminal could not be read")
	}
	d := parseDialog(screen)
	if d == nil {
		return fail(409, "The terminal shows no question to answer")
	}
	review := len(questions) > 1 || slices.ContainsFunc(questions, func(q store.Question) bool { return q.MultiSelect })
	// After an answer that stopped at the review, the review is all there is left to send.
	start := len(questions)
	if !d.review {
		start = slices.IndexFunc(questions, d.shows)
	} else if !review {
		return fail(409, "The terminal shows no question to answer")
	}
	if start < 0 {
		return fail(409, "The terminal shows another question than the agent asked: %q", d.question)
	}
	for i := start; i < len(questions); i++ {
		if err := a.one(d, questions[i], picks[i]); err != nil {
			return err
		}
		var (
			ok   bool
			what string
		)
		switch {
		case i+1 < len(questions):
			next := questions[i+1]
			what = "the next question, " + strconv.Quote(next.Question)
			d, ok = a.wait(func(d *dialog) bool { return d.shows(next) })
		case review:
			what = "the review of the answers"
			d, ok = a.wait(func(d *dialog) bool { return d != nil && d.review })
		default:
			what = "the question answered"
			d, ok = a.wait(func(d *dialog) bool { return d == nil })
		}
		if !ok {
			return stuck(what)
		}
	}
	if !review {
		return nil
	}
	if d.unanswered {
		return fail(409, "Claude Code says some questions are unanswered: answer them in the terminal.")
	}
	if !d.confirms(questions, picks) {
		return fail(409, "The terminal would send other answers than those picked, given there before: nothing was sent. Answer in the terminal.")
	}
	if d.cursor != 1 {
		return stuck("the cursor on Submit answers")
	}
	if err := a.press("Enter"); err != nil {
		return err
	}
	if _, ok := a.wait(func(d *dialog) bool { return d == nil }); !ok {
		return stuck("the answers sent")
	}
	return nil
}

// readPicks checks an answer to each question, before any key is pressed: one option or a text for a
// single-select question, any options and a text for a multi-select one, but something.
func readPicks(data map[string]any, questions []store.Question) ([]pick, error) {
	if names, ok := data["questions"]; ok {
		list, _ := names.([]any)
		same := len(list) == len(questions)
		for i := 0; same && i < len(list); i++ {
			text, _ := list[i].(string)
			same = squeezed(text) == squeezed(questions[i].Question)
		}
		if !same {
			return nil, fail(409, "The agent asked other questions since: look again")
		}
	}
	answers, _ := data["answers"].([]any)
	if len(answers) != len(questions) {
		return nil, fail(400, "Send one answer per question: %d", len(questions))
	}
	picks := make([]pick, len(questions))
	for i, item := range answers {
		q := questions[i]
		answer, _ := item.(map[string]any)
		if answer == nil {
			return nil, fail(400, "An answer is an object with options and text")
		}
		p := &picks[i]
		p.text = oneLine(str(answer, "text"))
		options, ok := answer["options"].([]any)
		if _, given := answer["options"]; given && !ok {
			return nil, fail(400, "options is a list of option numbers, from 0")
		}
		for _, o := range options {
			n, ok := o.(float64)
			if !ok || n != float64(int(n)) || n < 0 || int(n) >= len(q.Options) || slices.Contains(p.options, int(n)) {
				return nil, fail(400, "%q has options 0 to %d, each picked once", q.Question, len(q.Options)-1)
			}
			p.options = append(p.options, int(n))
		}
		switch {
		case len(q.Options) > 8:
			return nil, fail(409, "%q has too many options to answer from here: answer it in the terminal.", q.Question)
		case !q.MultiSelect && len(p.options)+min(len(p.text), 1) != 1:
			return nil, fail(400, "%q takes one option, or your own answer", q.Question)
		case len(p.options) == 0 && p.text == "":
			return nil, fail(400, "%q takes at least one option, or your own answer", q.Question)
		}
	}
	return picks, nil
}

// summary says what was answered, question by question, for the task's history and its last line.
func summary(questions []store.Question, picks []pick) string {
	parts := make([]string, len(questions))
	for i, q := range questions {
		var chosen []string
		for _, o := range picks[i].options {
			chosen = append(chosen, q.Options[o].Label)
		}
		if picks[i].text != "" {
			chosen = append(chosen, picks[i].text)
		}
		name := q.Header
		if name == "" {
			name = board.Clip(q.Question, 40)
		}
		parts[i] = name + ": " + strings.Join(chosen, ", ")
	}
	return strings.Join(parts, " · ")
}

// answer answers the AskUserQuestion dialog a task shows with the options picked, and your own answers.
// It locks only to read the board and to record: the keys and the reads after them take seconds.
func (s *Server) answer(r *http.Request) (any, error) {
	s.mu.Lock()
	task, sess, questions, picks, from, err := s.answerInput(r)
	if err == nil {
		err = s.idle(task.ID)
	}
	if err == nil {
		s.answering[task.ID] = true
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// Two answers at once would mix their keys: the task takes none but this one until it is done.
	defer func() {
		s.mu.Lock()
		delete(s.answering, task.ID)
		s.mu.Unlock()
	}()
	label := from.label(task)
	for i := range picks {
		if picks[i].text != "" {
			picks[i].text = board.Labeled(label, picks[i].text)
		}
	}
	a := &asker{s: s, sess: sess}
	err = a.answerAll(questions, picks)
	s.mu.Lock()
	defer s.mu.Unlock() // runs before the delete above, which takes the lock again
	if err != nil {
		if len(a.pressed) > 0 {
			if rerr := s.record(task, from, "keys", strings.Join(a.pressed, " ")); rerr != nil {
				return nil, rerr
			}
		}
		return nil, err
	}
	said := summary(questions, picks)
	if err := s.record(task, from, "answer", said); err != nil {
		return nil, err
	}
	if err := s.st.UpdateTask(task.ID, store.Fields{"last": board.Said(board.Labeled(label, said))}); err != nil {
		return nil, err
	}
	return s.refreshed(task.ID)
}

// idle refuses keys for a task while an answer types in its session. The caller holds s.mu.
func (s *Server) idle(taskID string) error {
	if s.answering[taskID] {
		return fail(409, "An answer is being typed in this session already")
	}
	return nil
}

// answerInput reads the board for answer: the task, its live session, its questions and the answers to them.
func (s *Server) answerInput(r *http.Request) (*store.Task, *store.Session, []store.Question, []pick, sender, error) {
	task, err := s.find(r)
	if err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	data, err := body(r)
	if err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	from, err := s.caller(r)
	if err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	if err := s.pressesFrom(from, task); err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	questions := task.Asked()
	if task.State != "needs" || task.AskKind != "dialog" || len(questions) == 0 {
		return nil, nil, nil, nil, sender{}, fail(409, "This task waits on no question from the agent")
	}
	picks, err := readPicks(data, questions)
	if err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	sess, err := s.reachable(task.ID)
	if err != nil {
		return nil, nil, nil, nil, sender{}, err
	}
	if sess == nil {
		return nil, nil, nil, nil, sender{}, fail(409, "This task has no live session to answer in")
	}
	if sess.Pane == "" && slices.ContainsFunc(picks, func(p pick) bool { return p.text != "" }) {
		return nil, nil, nil, nil, sender{}, fail(409, "The session runs in Herdr, which cannot type an answer: pick an option, or answer in Herdr.")
	}
	return task, sess, questions, picks, from, nil
}
