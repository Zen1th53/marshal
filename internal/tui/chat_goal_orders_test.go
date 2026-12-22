package tui

import "testing"

func TestSplitGoalOrders(t *testing.T) {
	const unclear = "" // orders are there, but the message stays whole
	for _, tc := range []struct{ body, goal string }{
		{"a tide command. Make one single task for it and build it.", "a tide command."},
		{"a tide command. Please make the tasks, then build them.", "a tide command."},
		{"a tide command; then create one task from it; build it", "a tide command"},
		{"a tide command, standard library only.\n1. Make one task for it\n2. Build it with codex", "a tide command, standard library only."},
		{"a tide command. Draw the architecture.", "a tide command."},
		{"a tide command. Prints HH:MM. Also split it into three small tasks and build them all.", unclear},
		{"a tide command that prints “High tide. Build it.” at noon. Build it.", "a tide command that prints “High tide. Build it.” at noon."},
		{`a 5" label printer. Make a task for it and build it.`, `a 5" label printer.`},
		{"a tide command, make one task for it and build it", unclear},
		{"a tide command. Build it. It must print HH:MM.", unclear},
		{"a tide command. Build it with the standard library only.", unclear},
		{"a tide command. Ask claude to review it.", unclear},
		{"a tide command. Don't make tasks yet.", unclear},
	} {
		if goal, orders := splitGoalOrders("Save the goal: " + tc.body); !orders || goal != tc.goal {
			t.Errorf("%q = goal %q, orders %v; want goal %q with orders", tc.body, goal, orders, tc.goal)
		}
	}
	for _, body := range []string{
		"Document the interface",
		"build a parser and test examples",
		"a formatter. Use the standard library only. Write the output to stdout. Add a README.",
		"a formatter. Make it fast. Keep it small.",
		"a planner. Run on Linux and macOS. Build examples for the docs.",
		"Describe the parser. Show “Make one task for it. Build it.” in the help.",
		"a service, version 1.0.8 or later, e.g. for ports 80, 443 and 8080",
	} {
		if goal, orders := splitGoalOrders("Save the goal: " + body); orders {
			t.Errorf("%q was read as goal %q with orders", body, goal)
		}
	}
	for _, text := range []string{"", "Save the goal:", "save the goals: build it", "/goal a tide command. Build it.", "build it"} {
		if goal, orders := splitGoalOrders(text); orders || goal != "" {
			t.Errorf("%q = %q, %v; want no goal message", text, goal, orders)
		}
	}
}
