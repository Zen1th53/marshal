package terminal

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The card of a plan that an engine wants to be approved: the plan stands on it, and one
// click approves it or opens the box for what is to be different.

const approve, changeIt = "Approve", "Change it"

// answerButtons are the choices of a question and, where words are taken, one more for a
// no with the reason.
func answerButtons(key int, choices []QuestionChoice, words bool) []screen.Button {
	buttons := plainButtons(key, choices)
	if i := slices.IndexFunc(choices, QuestionChoice.saysNo); i >= 0 && words {
		buttons = append(buttons, screen.Button{ID: withWords(key, i), Label: choices[i].no() + ", and say why"})
	}
	return buttons
}

func plainButtons(key int, choices []QuestionChoice) []screen.Button {
	var all []screen.Button
	for i, c := range choices {
		all = append(all, screen.Button{ID: numbered(answer+strconv.Itoa(key)+".", i), Label: c.Label})
	}
	return all
}

func withWords(key, choice int) string {
	return numbered(answerWords+strconv.Itoa(key)+".", choice)
}

// planChoices calls the one yes of a plan "Approve" when the engine has only a general word
// for it. Several ways to say yes keep their own names.
func planChoices(choices []QuestionChoice) []QuestionChoice {
	yes := -1
	for i, c := range choices {
		if c.saysNo() {
			continue
		}
		if yes >= 0 {
			return choices
		}
		yes = i
	}
	if yes < 0 {
		return choices
	}
	switch strings.ToLower(strings.Trim(oneLine(choices[yes].Label), ".! ")) {
	case "yes", "allow", "ok", "accept", "approved":
		choices = slices.Clone(choices)
		choices[yes].Label = approve
	}
	return choices
}

// planButtons are the choices of a plan. "Change it" asks what is to be different; an
// engine's own no without words stays beside it.
func planButtons(key int, choices []QuestionChoice, words bool) []screen.Button {
	buttons := plainButtons(key, choices)
	no := slices.IndexFunc(choices, QuestionChoice.saysNo)
	if no < 0 || !words {
		return buttons
	}
	if strings.HasPrefix(strings.ToLower(oneLine(choices[no].Label)), "change") {
		buttons[no].ID = withWords(key, no)
		return buttons
	}
	return append(buttons, screen.Button{ID: withWords(key, no), Label: changeIt})
}
