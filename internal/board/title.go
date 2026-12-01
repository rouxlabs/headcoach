package board

import (
	"database/sql"
	"errors"

	"github.com/rouxlabs/headcoach/internal/store"
)

// titledInHC tells whether a task from before the titled column got its title in hc, from what is left:
// a title that is not one of those the board makes of the first prompt.
func titledInHC(t *store.Task) bool {
	if t.Source == "schedule" {
		return true
	}
	_, prompt := SplitLabel(t.Prompt)
	return t.Title != Cleared && t.Title != TitleFromPrompt(prompt) && t.Title != Clip(FirstLine(prompt), 90)
}

// Retitle takes the names Claude Code gives a task's session in its transcript, empty for none found, and
// shows the one that wins: a title set in hc, then the one /rename set, then the latest its model wrote,
// then the first prompt, which the task keeps. It reports whether the title changed. Naming a task is not
// activity of its own: updated_at stays.
func (b *Board) Retitle(taskID, ai, custom string) (bool, error) {
	var aiNow, customNow string
	err := b.st.QueryRow("SELECT ai_title, custom_title FROM tasks WHERE id = ?", taskID).Scan(&aiNow, &customNow)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // deleted while its transcript was read
	}
	if err != nil {
		return false, err
	}
	task, err := b.st.Task(taskID)
	if err != nil || task == nil {
		return false, err
	}
	if task.Titled < 0 {
		task.Titled = 0
		if titledInHC(task) {
			task.Titled = 1
		}
	}
	if ai == "" {
		ai = aiNow
	}
	if custom == "" {
		custom = customNow
	}
	title := task.Title
	switch {
	case task.Titled == 1, fresh(task): // the one a /clear opened is named by its first prompt
	case custom != "":
		title = Clip(custom, 200)
	case ai != "":
		title = Clip(ai, 200)
	}
	_, err = b.st.Exec("UPDATE tasks SET titled = ?, ai_title = ?, custom_title = ?, title = ? WHERE id = ?",
		task.Titled, ai, custom, title, taskID)
	return title != task.Title, err
}
