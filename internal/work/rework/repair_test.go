package rework

import (
	"strings"
	"testing"
)

func TestGoOnExplainsRefusedConnection(t *testing.T) {
	const why = "src/basket/basket.go, line 8: basket points sideways to catalog."
	task := Told{CutOff: true, Report: "Join: src/node.json record catalog"}
	task.Refusal = why
	for _, message := range []string{Brief(task), Again(task)} {
		if !strings.Contains(message, why) || !strings.Contains(message, "new Join:") {
			t.Error(message)
		}
	}
}
