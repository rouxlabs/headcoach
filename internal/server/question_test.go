package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rouxlabs/headcoach/internal/store"
)

// The screens in testdata/question are captures of Claude Code 2.1.332 in a 120 by 45 tmux pane, asked
// for the two questions below, then for one at a time. Runs of blank lines are squeezed and the banner
// is cut. The states a capture was not saved in were copied from the pane by hand.

var (
	colorQ = obj{"question": "Which color do you like?", "header": "Color", "multiSelect": false, "options": []any{
		obj{"label": "Red", "description": "warm"}, obj{"label": "Green", "description": "calm"}, obj{"label": "Blue", "description": "cool"},
	}}
	fruitsQ = obj{"question": "Which fruits do you eat?", "header": "Fruits", "multiSelect": true, "options": []any{
		obj{"label": "Apple", "description": "crunchy"}, obj{"label": "Banana", "description": "soft"}, obj{"label": "Cherry", "description": "small"},
	}}
	sizeQ = obj{"question": "Which size?", "header": "Size", "options": []any{
		obj{"label": "Small (S)", "description": "small"}, obj{"label": "Medium (M)", "description": "medium"}, obj{"label": "Large (L)", "description": "large"},
	}}
	petsQ = obj{"question": "Which pets do you have?", "header": "Pets", "multiSelect": true, "options": []any{
		obj{"label": "Cat", "description": "meows"}, obj{"label": "Dog", "description": "barks"}, obj{"label": "Fish", "description": "swims"},
	}}
	deployQ = obj{"question": "Should I run `make deploy` against the **staging** cluster now, or wait until the flaky integration test in internal/server/api_test.go is fixed and the release branch has been cut by the team?",
		"header": "Deploy", "options": []any{
			obj{"label": "Deploy now", "description": "Runs `make deploy` immediately"}, obj{"label": "Wait", "description": "Hold off until the test is fixed"},
		}}
)

// The 13 and 14 screens are Polish questions in short panes, 180 columns wide: 13 in a Herdr pane 19 rows
// high, read with herdr agent read --source visible, 14 in tmux 15 rows high.
var (
	widokQ = obj{"question": "Ktory widok testujesz teraz? Sprawdz tez link w tresci: https://github.com/rouxlabs/headcoach",
		"header": "Widok", "options": []any{
			obj{"label": "Telefon"}, obj{"label": "Desktop"}, obj{"label": "Oba naraz"},
		}}
	widok4Q = obj{"question": "Ktory widok testujesz teraz?", "header": "Widok", "options": []any{
		obj{"label": "Telefon"}, obj{"label": "Desktop"}, obj{"label": "Oba naraz"}, obj{"label": "Zaden"},
	}}
	kartaQ = obj{"question": "Co dziala dobrze w nowej karcie pytania?", "header": "Karta", "multiSelect": true, "options": []any{
		obj{"label": "Duze przyciski"}, obj{"label": "Opisy opcji"}, obj{"label": "Pole Other"}, obj{"label": "Linki"},
	}}
)

func capture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "question", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// asking makes a live task whose session shows an AskUserQuestion dialog of those questions.
func (f *fixture) asking(questions ...any) string {
	f.t.Helper()
	id := f.live()
	f.hook("PreToolUse", "s1", obj{"tool_name": "AskUserQuestion", "tool_input": obj{"questions": questions}})
	return id
}

func TestParseDialog(t *testing.T) {
	for _, c := range []struct {
		name, question string
		review         bool
		cursor         int
		rows           string // each row: its number, then x when checked, [ ] when not, or nothing
	}{
		{"01-q1", "Which color do you like?", false, 1, "1 2 3 4 5"},
		{"02-q2-multi", "Which fruits do you eat?", false, 1, "1[ ] 2[ ] 3[ ] 4[ ] 0 5"},
		{"02b-q2-toggled", "Which fruits do you eat?", false, 1, "1x 2[ ] 3x 4[ ] 0 5"},
		{"02c-q2-on-type", "Which fruits do you eat?", false, 4, "1x 2[ ] 3x 4[ ] 0 5"},
		{"03-q2-multi-typed", "Which fruits do you eat?", false, 4, "1x 2[ ] 3x 4x 0 5"},
		{"04-q2-on-submit", "Which fruits do you eat?", false, 0, "1x 2[ ] 3x 4x 0 5"},
		{"05-review", "", true, 1, "1 2"},
		{"06a-q1-revisited", "Which color do you like?", false, 2, "1 2 3 4 5"},
		{"06-q1-typed", "Which color do you like?", false, 4, "1 2 3 4 5"},
		{"07-single", "Which size?", false, 1, "1 2 3 4 5"},
		{"08-single-multi", "Which pets do you have?", false, 1, "1[ ] 2[ ] 3[ ] 4[ ] 0 5"},
		{"09-review-unanswered", "", true, 1, "1 2"},
		{"12-long-question", deployQ["question"].(string), false, 1, "1 2 3 4"},
		// A short pane scrolls the options, and cuts the tabs off a shorter one.
		{"13a-short-q1", widokQ["question"].(string), false, 1, "1 2 3 4 5"},
		{"13b-short-q2", "Co dziala dobrze w nowej karcie pytania?", false, 1, "1[ ] 2[ ] 3[ ] 4[ ] 0 6"},
		{"13c-scrolled-on-type", "Co dziala dobrze w nowej karcie pytania?", false, 5, "2[ ] 3[ ] 4[ ] 5[ ] 0 6"},
		{"14a-scrolled-single", "Ktory widok testujesz teraz?", false, 1, "1 2 3 6"},
		{"14b-scrolled-multi", "Co dziala dobrze w nowej karcie pytania?", false, 1, "1[ ] 2[ ] 3[ ] 0 6"},
		{"14c-scrolled-multi-on-4", "Co dziala dobrze w nowej karcie pytania?", false, 4, "2[ ] 3[ ] 4[ ] 0 6"},
		{"14f-scrolled-multi-typed", "Co dziala dobrze w nowej karcie pytania?", false, 5, "3[ ] 4x 5x 0 6"},
		{"14g-scrolled-multi-on-submit", "Co dziala dobrze w nowej karcie pytania?", false, 0, "3[ ] 4x 5x 0 6"},
		{"14h-scrolled-review", "", true, 1, "1 2"},
	} {
		d := parseDialog(capture(t, c.name))
		if d == nil {
			t.Errorf("%s: no dialog", c.name)
			continue
		}
		var rows []string
		for _, r := range d.rows {
			s := string(rune('0' + r.number))
			if r.box && r.checked {
				s += "x"
			} else if r.box {
				s += "[ ]"
			}
			rows = append(rows, s)
		}
		if d.question != c.question || d.review != c.review || d.cursor != c.cursor || strings.Join(rows, " ") != c.rows {
			t.Errorf("%s: got %q review %v cursor %d rows %q", c.name, d.question, d.review, d.cursor, strings.Join(rows, " "))
		}
	}
	// What a dialog leaves in the conversation once answered is no dialog, and neither is a prompt.
	for _, screen := range []string{capture(t, "11-after-submit"), "", "❯ 1. Yes\n  2. No"} {
		if d := parseDialog(screen); d != nil {
			t.Errorf("a dialog in %q: %+v", screen, d)
		}
	}
	if d := parseDialog(capture(t, "09-review-unanswered")); !d.unanswered {
		t.Error("the review warns of no unanswered question")
	}
	if d := parseDialog(capture(t, "06-q1-typed")); d.rows[3].text != "purple" || d.rows[1].text != "Green ✔" {
		t.Errorf("rows %+v", d.rows)
	}
	// The review lists what it would send; a long line wraps under its own.
	eq(t, parseDialog(capture(t, "05-review")).answers, []reviewed{
		{"Which color do you like?", "Green"}, {"Which fruits do you eat?", "Apple, Cherry, mango"},
	})
	// A long question is quoted in the review too.
	eq(t, parseDialog(capture(t, "13d-short-review")).answers, []reviewed{
		{widokQ["question"].(string), "Telefon"}, {"Co dziala dobrze w nowej karcie pytania?", "Opisy opcji, Linki, kiwi"},
	})
	// Cut at the top, the review says so under its answers.
	eq(t, parseDialog(capture(t, "14h-scrolled-review")).answers, []reviewed{
		{"Ktory widok testujesz teraz?", "Zaden"}, {"Co dziala dobrze w nowej karcie pytania?", "Linki, Duze przyciski, mango"},
	})
	wrapped := "Review your answers\n\n ● Which color do you like? See\n   https://example.com for ideas.\n   → Green, and a long\n     answer of mine\n\n❯ 1. Submit answers\n  2. Cancel"
	eq(t, parseDialog(wrapped).answers, []reviewed{{"Which color do you like? See https://example.com for ideas.", "Green, and a long answer of mine"}})
}

func TestTheDetailCarriesTheQuestions(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	task := f.get("/api/tasks/" + id).data
	questions, _ := task["questions"].([]any)
	eq(t, []any{len(questions), task["can_type"], task["can_reply"]}, []any{2, true, false})
	eq(t, questions[1], obj{"question": "Which fruits do you eat?", "header": "Fruits", "multi_select": true, "options": []any{
		obj{"label": "Apple", "description": "crunchy"}, obj{"label": "Banana", "description": "soft"}, obj{"label": "Cherry", "description": "small"},
	}})
	// The list, polled every two seconds, leaves them out.
	listed := f.get("/api/tasks").data["tasks"].([]any)[0].(obj)
	if _, ok := listed["questions"]; ok || listed["ask"] != "Which color do you like?" {
		t.Errorf("listed %v", listed)
	}
	// Answered in the terminal, the dialog takes its questions along.
	f.hook("PostToolUse", "s1", obj{"tool_name": "AskUserQuestion"})
	if _, ok := f.get("/api/tasks/" + id).data["questions"]; ok {
		t.Error("an answered dialog keeps its questions")
	}
	// A plan to approve is a dialog without any.
	f.hook("PreToolUse", "s1", obj{"tool_name": "ExitPlanMode", "tool_input": obj{"plan": "..."}})
	if _, ok := f.get("/api/tasks/" + id).data["questions"]; ok {
		t.Error("a plan has questions")
	}
	// A closed session has no dialog to answer.
	f.asking(colorQ)
	delete(f.tmux.known, "%1")
	if _, ok := f.get("/api/tasks/" + id).data["questions"]; ok {
		t.Error("a closed session shows questions")
	}
}

func TestAnswerTwoQuestions(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	f.tmux.screen = capture(t, "01-q1")
	f.tmux.screens = []string{
		capture(t, "02-q2-multi"),       // 2 picks Green and goes on
		capture(t, "02b-q2-toggled"),    // 1 and 3 check Apple and Cherry
		capture(t, "02c-q2-on-type"),    // the cursor goes down to the free text option
		capture(t, "03-q2-multi-typed"), // typing checks it
		capture(t, "04-q2-on-submit"),   // down to Submit
		capture(t, "05-review"),         // Enter on it opens the review
		capture(t, "11-after-submit"),   // Enter on Submit answers sends them
	}
	out := f.ok(f.post("/api/tasks/"+id+"/answer", obj{
		"questions": []any{"Which color do you like?", "Which fruits  do you eat?"},
		"answers":   []any{obj{"options": []any{1}}, obj{"options": []any{0, 2}, "text": " mango\n"}},
	}))
	eq(t, f.tmux.pressed, []string{"%1|2", "%1|1 3", "%1|Down Down Down", "%1|Down", "%1|Enter", "%1|Enter"})
	eq(t, f.tmux.typed, []string{"%1|mango"})
	eq(t, out.str("last"), "You: Color: Green · Fruits: Apple, Cherry, mango")
	sent, _ := f.st.Messages(id)
	eq(t, []string{sent[0].Kind, sent[0].Sender, sent[0].Text}, []string{"answer", "you", "Color: Green · Fruits: Apple, Cherry, mango"})
}

func TestAnswerInYourOwnWords(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	// You went back to the first question in the terminal: Green is picked, the cursor on it.
	f.tmux.screen = capture(t, "06a-q1-revisited")
	f.tmux.screens = []string{
		capture(t, "06b-q1-on-type"),                                       // 4 moves to the free text option
		capture(t, "06-q1-typed"),                                          // where the answer is typed
		capture(t, "06c-q2-after-typed"),                                   // Enter goes on, to the second question answered already
		capture(t, "04-q2-on-submit"),                                      // nothing to change there: down to Submit
		strings.Replace(capture(t, "05-review"), "→ Green", "→ purple", 1), // the review, with what was typed
		capture(t, "11-after-submit"),                                      // sent
		capture(t, "11-after-submit"),
	}
	f.ok(f.post("/api/tasks/"+id+"/answer", obj{
		"answers": []any{obj{"text": "purple"}, obj{"options": []any{2, 0}, "text": "mango"}},
	}))
	eq(t, f.tmux.pressed, []string{"%1|4", "%1|Enter", "%1|Down Down Down Down", "%1|Enter", "%1|Enter"})
	eq(t, f.tmux.typed, []string{"%1|purple"})

	// Your own answer to a question answered already in another way is left to the terminal.
	f.asking(colorQ, fruitsQ)
	f.tmux.pressed, f.tmux.typed = nil, nil
	f.tmux.screen, f.tmux.screens = capture(t, "06c-q2-after-typed"), nil
	for _, fruits := range []obj{{"options": []any{0, 2}, "text": "kiwi"}, {"options": []any{0, 2}}} {
		f.wantError(f.post("/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{0}}, fruits}}), 409)
	}
	eq(t, []any{len(f.tmux.pressed), len(f.tmux.typed)}, []any{0, 0})
}

func TestAnswerOneQuestion(t *testing.T) {
	f := newFixture(t)
	// A lone question with one answer has no review: the digit sends it.
	id := f.asking(sizeQ)
	f.tmux.screen, f.tmux.screens = capture(t, "07-single"), []string{capture(t, "11-after-submit")}
	out := f.ok(f.post("/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{1}}}}))
	eq(t, f.tmux.pressed, []string{"%1|2"})
	eq(t, out.str("last"), "You: Size: Medium (M)")

	// A long question is drawn as a quote, as written: Markdown and all.
	f.asking(deployQ)
	f.tmux.pressed = nil
	f.tmux.screen, f.tmux.screens = capture(t, "12-long-question"), []string{capture(t, "11-after-submit")}
	f.ok(f.post("/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{1}}}}))
	eq(t, f.tmux.pressed, []string{"%1|2"})

	// A lone multi-select question has a review.
	f.asking(petsQ)
	f.tmux.pressed = nil
	pets := capture(t, "08-single-multi")
	cat := strings.Replace(pets, "[ ] Cat", "[✔] Cat", 1)
	onSubmit := strings.Replace(strings.Replace(cat, "❯ 1.", "  1.", 1), "     Submit", "❯    Submit", 1)
	f.tmux.screen = pets
	f.tmux.screens = []string{cat, onSubmit, capture(t, "10-review-single-multi"), capture(t, "11-after-submit")}
	f.ok(f.post("/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{0}}}}))
	eq(t, f.tmux.pressed, []string{"%1|1", "%1|Down Down Down Down", "%1|Enter", "%1|Enter"})

	// A review that says a question is unanswered is not sent.
	f.asking(petsQ)
	f.tmux.pressed = nil
	f.tmux.screen = pets
	f.tmux.screens = []string{cat, onSubmit, capture(t, "09-review-unanswered")}
	f.wantError(f.post("/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{0}}}}), 409)
	eq(t, f.tmux.pressed, []string{"%1|1", "%1|Down Down Down Down", "%1|Enter"})
	sent, _ := f.st.Messages(id)
	eq(t, []string{sent[len(sent)-1].Kind, sent[len(sent)-1].Text}, []string{"keys", "1 Down Down Down Down Enter"})
}

func TestAnswerStopsWhenTheTerminalDoesNotFollow(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	path := "/api/tasks/" + id + "/answer"
	both := obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{0}}}}

	// Another question, no question, or other options than the agent asked: no key at all.
	for _, screen := range []string{
		capture(t, "07-single"), capture(t, "11-after-submit"), capture(t, "05-review"),
		strings.Replace(capture(t, "01-q1"), "  3. Blue", "  3. Pink", 1),
		strings.Replace(capture(t, "01-q1"), "  4. Type something.\n", "", 1),
	} {
		f.tmux.screen = screen
		f.wantError(f.post(path, both), 409)
	}
	f.tmux.screen = ""
	f.wantError(f.post(path, both), 502)
	eq(t, len(f.tmux.pressed), 0)

	// A key the dialog does not follow is the last one sent.
	f.tmux.screen, f.tmux.screens = capture(t, "01-q1"), []string{capture(t, "01-q1")}
	f.wantError(f.post(path, both), 409)
	eq(t, f.tmux.pressed, []string{"%1|2"})

	// Text in the free text option already is not added to.
	f.tmux.pressed = nil
	f.tmux.screen, f.tmux.screens = capture(t, "06-q1-typed"), nil
	f.wantError(f.post(path, obj{"answers": []any{obj{"text": "teal"}, obj{"options": []any{0}}}}), 409)
	eq(t, []any{len(f.tmux.pressed), len(f.tmux.typed)}, []any{0, 0})

	// On the free text option a digit would be typed in it: the cursor goes up a row first.
	f.tmux.pressed = nil
	onType := capture(t, "06b-q1-on-type")
	f.tmux.screen, f.tmux.screens = onType, []string{capture(t, "06a-q1-revisited"), capture(t, "02-q2-multi")}
	f.wantError(f.post(path, both), 409)
	eq(t, f.tmux.pressed, []string{"%1|Up Up", "%1|Enter", "%1|1"})
	f.tmux.pressed = nil
	onOther := capture(t, "02c-q2-on-type")
	onCherry := strings.Replace(strings.Replace(onOther, "❯ 4. [ ]", "  4. [ ]", 1), "  3. [✔] Cherry", "❯ 3. [✔] Cherry", 1)
	f.tmux.screen, f.tmux.screens = onOther, []string{onCherry}
	f.wantError(f.post(path, both), 409)
	eq(t, f.tmux.pressed, []string{"%1|Up", "%1|3"})

	f.tmux.fail = "pane is dead"
	f.tmux.screen = capture(t, "06b-q1-on-type")
	f.wantError(f.post(path, obj{"answers": []any{obj{"text": "teal"}, obj{"options": []any{0}}}}), 502)
}

func TestAnswerSendsOnlyTheAnswersPicked(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	path := "/api/tasks/" + id + "/answer"
	picked := obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{0, 2}, "text": "mango"}}}

	// Purple was picked in the terminal before the board came to the fruits: the review says so, and is not sent.
	f.tmux.screen = capture(t, "06c-q2-after-typed")
	f.tmux.screens = []string{capture(t, "04-q2-on-submit"), strings.Replace(capture(t, "05-review"), "→ Green", "→ purple", 1)}
	f.wantError(f.post(path, picked), 409)
	eq(t, f.tmux.pressed, []string{"%1|Down Down Down Down", "%1|Enter"})
	sent, _ := f.st.Messages(id)
	eq(t, []string{sent[len(sent)-1].Kind, sent[len(sent)-1].Text}, []string{"keys", "Down Down Down Down Enter"})
	if f.task(id).Last == "You: Color: Green · Fruits: Apple, Cherry, mango" {
		t.Error("the last line claims answers that were not sent")
	}

	// An answer that stopped at the review is sent again when the review shows what was picked.
	f.tmux.pressed = nil
	f.tmux.screen, f.tmux.screens = capture(t, "05-review"), []string{capture(t, "11-after-submit")}
	out := f.ok(f.post(path, picked))
	eq(t, f.tmux.pressed, []string{"%1|Enter"})
	eq(t, out.str("last"), "You: Color: Green · Fruits: Apple, Cherry, mango")

	// A lone question with one answer has no review to come back to.
	f.asking(sizeQ)
	f.tmux.pressed = nil
	f.tmux.screen = capture(t, "10-review-single-multi")
	f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{0}}}}), 409)
	eq(t, len(f.tmux.pressed), 0)
}

func TestAnswerScrolledOptions(t *testing.T) {
	f := newFixture(t)
	id := f.asking(widok4Q, kartaQ)
	path := "/api/tasks/" + id + "/answer"
	// Zaden is out of sight: the arrows bring the cursor to it. The screens with a + were made from the
	// captures by hand.
	onZaden := strings.NewReplacer("❯ 1. Telefon\n     Szuflada na pelnym ekranie\n", "", "  2. Desktop", "↑ 2. Desktop",
		"↓ 3. Oba naraz\n     Oba widoki", "  3. Oba naraz\n     Oba widoki\n❯ 4. Zaden\n     Nic").Replace(capture(t, "14a-scrolled-single"))
	duze := strings.Replace(capture(t, "14b-scrolled-multi"), "[ ] Duze", "[✔] Duze", 1)
	f.tmux.screen = capture(t, "14a-scrolled-single")
	f.tmux.screens = []string{
		onZaden,                               // + Down Down Down
		capture(t, "14b-scrolled-multi"),      // Enter picks it, the tabs scroll away
		duze,                                  // + 1 checks the first option, in sight
		capture(t, "14c-scrolled-multi-on-4"), // Linki is out of sight: Down Down Down
		capture(t, "14d-scrolled-multi-4-checked"), // Space checks it
		capture(t, "14e-scrolled-multi-on-type"),   // Down to the free text option
		capture(t, "14f-scrolled-multi-typed"),     // typed
		capture(t, "14g-scrolled-multi-on-submit"), // Down to Submit
		capture(t, "14h-scrolled-review"),          // Enter: the review lists the options as they were checked
		capture(t, "11-after-submit"),              // sent
	}
	out := f.ok(f.post(path, obj{"answers": []any{obj{"options": []any{3}}, obj{"options": []any{0, 3}, "text": "mango"}}}))
	eq(t, f.tmux.pressed, []string{"%1|Down Down Down", "%1|Enter", "%1|1", "%1|Down Down Down", "%1|Space", "%1|Down", "%1|Down", "%1|Enter", "%1|Enter"})
	eq(t, f.tmux.typed, []string{"%1|mango"})
	eq(t, out.str("last"), "You: Widok: Zaden · Karta: Duze przyciski, Linki, mango")

	// Rows missing with no arrow to say they scrolled away are not the question's.
	f.asking(widok4Q, kartaQ)
	f.tmux.pressed = nil
	f.tmux.screen, f.tmux.screens = strings.Replace(capture(t, "14a-scrolled-single"), "↓ 3.", "  3.", 1), nil
	f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{0}}, obj{"options": []any{0}}}}), 409)
	eq(t, len(f.tmux.pressed), 0)

	// The dialog the phone failed on: the free text option scrolled out of a Herdr pane 19 rows high.
	id = f.asking(widokQ, kartaQ)
	path = "/api/tasks/" + id + "/answer"
	f.tmux.screen = capture(t, "13b-short-q2")
	f.tmux.screens = []string{strings.Replace(capture(t, "13b-short-q2"), "[ ] Linki", "[✔] Linki", 1)}
	r := f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{3}}}}), 409)
	eq(t, f.tmux.pressed, []string{"%1|4", "%1|Down Down Down Down Down"})
	if !strings.Contains(r.str("error"), "cursor on Submit") {
		t.Errorf("error %q", r.str("error"))
	}

	// Its review quotes the long question, and is sent again when it shows the answers picked.
	f.tmux.pressed = nil
	f.tmux.screen, f.tmux.screens = capture(t, "13d-short-review"), []string{capture(t, "11-after-submit")}
	f.ok(f.post(path, obj{"answers": []any{obj{"options": []any{0}}, obj{"options": []any{1, 3}, "text": "kiwi"}}}))
	eq(t, f.tmux.pressed, []string{"%1|Enter"})
}

func TestSameAnswer(t *testing.T) {
	q := store.Question{Options: []store.Option{{Label: "Apple"}, {Label: "Apple pie"}, {Label: "Kiwi"}}, MultiSelect: true}
	for _, c := range []struct {
		shown string
		p     pick
		want  bool
	}{
		{"Apple, Kiwi", pick{options: []int{0, 2}}, true},
		{"Kiwi, Apple", pick{options: []int{0, 2}}, true},
		{"Apple pie, Apple, mango", pick{options: []int{0, 1}, text: "mango"}, true},
		{"mango", pick{text: "mango"}, true},
		{"Apple", pick{options: []int{0, 2}}, false},
		{"Apple, Kiwi, Apple pie", pick{options: []int{0, 2}}, false},
		{"Kiwi, mango", pick{options: []int{2}, text: "kiwi"}, false},
		{"mango, Kiwi", pick{options: []int{2}, text: "mango"}, false},
	} {
		if got := sameAnswer(c.shown, q, c.p); got != c.want {
			t.Errorf("sameAnswer(%q, %+v) = %v", c.shown, c.p, got)
		}
	}
}

func TestOneAnswerAtATime(t *testing.T) {
	f := newFixture(t)
	id := f.asking(sizeQ)
	path := "/api/tasks/" + id
	f.tmux.screen, f.tmux.screens = capture(t, "07-single"), []string{capture(t, "11-after-submit")}
	var during []response
	f.tmux.onKeys = func() {
		during = append(during, f.post(path+"/answer", obj{"answers": []any{obj{"options": []any{0}}}}),
			f.post(path+"/keys", obj{"keys": []any{"Enter"}}), f.post(path+"/reply", obj{"text": "small"}),
			f.post(path+"/reset", nil))
	}
	f.ok(f.post(path+"/answer", obj{"answers": []any{obj{"options": []any{1}}}}))
	for _, r := range during {
		f.wantError(r, 409)
		eq(t, r.str("error"), "An answer is being typed in this session already")
	}
	eq(t, f.tmux.pressed, []string{"%1|2"})

	// Done, or stopped, the answer lets the session take keys again.
	f.ok(f.post(path+"/keys", obj{"keys": []any{"Enter"}}))
	f.asking(sizeQ)
	f.tmux.screen, f.tmux.screens = capture(t, "07-single"), []string{capture(t, "07-single")}
	f.wantError(f.post(path+"/answer", obj{"answers": []any{obj{"options": []any{1}}}}), 409)
	f.ok(f.post(path+"/keys", obj{"keys": []any{"Enter"}}))
	eq(t, len(f.srv.answering), 0)
}

// The keys of an answer carry no label either: a session answers only in the tasks it drives.
func TestAnswerOnlyInTheTasksASessionDrives(t *testing.T) {
	f := newFixture(t)
	id := f.asking(sizeQ)
	f.tmux.known["%2"] = true
	other := f.hook("UserPromptSubmit", "s2", obj{"prompt": "coordinate"}, "X-Tmux-Pane", "%2")
	f.tmux.screen, f.tmux.screens = capture(t, "07-single"), []string{capture(t, "11-after-submit")}
	path, data := "/api/tasks/"+id+"/answer", obj{"answers": []any{obj{"options": []any{1}}}}

	// Not sideways, not into itself, nor from an agent the board cannot place.
	for _, h := range [][]string{{"X-HC-Session", "s2"}, {"X-HC-Session", "s1"}, {"X-HC-Agent", "1"}} {
		f.wantError(f.do("POST", path, data, h...), 403)
	}
	eq(t, len(f.tmux.pressed), 0)

	f.ok(f.patch("/api/tasks/"+id, obj{"parent": other}))
	f.ok(f.do("POST", path, data, "X-HC-Session", "s2"))
	eq(t, f.tmux.pressed, []string{"%1|2"})
}

func TestAnswerChecksTheAnswers(t *testing.T) {
	f := newFixture(t)
	id := f.asking(colorQ, fruitsQ)
	path := "/api/tasks/" + id + "/answer"
	f.tmux.screen = capture(t, "01-q1")
	for _, answers := range []any{
		nil, "x", []any{obj{"options": []any{1}}},
		[]any{obj{"options": []any{0, 1}}, obj{"options": []any{0}}},              // two colors
		[]any{obj{"options": []any{1}, "text": "teal"}, obj{"options": []any{0}}}, // a color and your own
		[]any{obj{}, obj{"options": []any{0}}},                                    // no color
		[]any{obj{"options": []any{1}}, obj{"options": []any{}}},                  // no fruit
		[]any{obj{"options": []any{3}}, obj{"options": []any{0}}},                 // no such color
		[]any{obj{"options": []any{1}}, obj{"options": []any{0, 0}}},              // the same fruit twice
		[]any{obj{"options": []any{1.5}}, obj{"options": []any{0}}},               // half a color
		[]any{obj{"options": 1}, obj{"options": []any{0}}},                        // not a list
		[]any{"Green", obj{"options": []any{0}}},                                  // not an object
		[]any{obj{"text": "\x1b"}, obj{"options": []any{0}}},                      // nothing left once on one line
	} {
		f.wantError(f.post(path, obj{"answers": answers}), 400)
	}
	// Questions asked since the board read them.
	f.wantError(f.post(path, obj{"questions": []any{"Which size?"}, "answers": []any{obj{"options": []any{1}}}}), 409)
	eq(t, len(f.tmux.pressed), 0)

	// A permission prompt, or no dialog at all, takes no answer.
	f.hook("PostToolUse", "s1", obj{"tool_name": "AskUserQuestion"})
	f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{0}}}}), 409)
	f.hook("Notification", "s1", obj{"notification_type": "permission_prompt", "message": "Claude needs your permission to use Bash"})
	f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{0}}}}), 409)
	// Nor does a session closed meanwhile.
	f.asking(colorQ, fruitsQ)
	delete(f.tmux.known, "%1")
	f.wantError(f.post(path, obj{"answers": []any{obj{"options": []any{1}}, obj{"options": []any{0}}}}), 409)
	eq(t, len(f.tmux.pressed), 0)
}

func TestAnswerInHerdrPicksOptionsOnly(t *testing.T) {
	f := newFixture(t)
	id, socket := f.inHerdr()
	f.hook("PreToolUse", "s1", obj{"tool_name": "AskUserQuestion", "tool_input": obj{"questions": []any{sizeQ}}})
	eq(t, f.get("/api/tasks/" + id).data["can_type"], false)
	path := "/api/tasks/" + id + "/answer"
	f.herdr.screen = capture(t, "07-single")
	f.wantError(f.post(path, obj{"answers": []any{obj{"text": "XL"}}}), 409)
	eq(t, len(f.herdr.pressed), 0)
	f.herdr.screens = []string{capture(t, "11-after-submit")}
	f.ok(f.post(path, obj{"answers": []any{obj{"options": []any{2}}}}))
	eq(t, f.herdr.pressed, []string{"w1:p2|3|" + socket})
	eq(t, []any{len(f.tmux.pressed), len(f.tmux.typed)}, []any{0, 0})
}
