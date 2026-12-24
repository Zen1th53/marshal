//go:build linux

package tui

import "testing"

func TestMessagesNameButtonsNotCommands(t *testing.T) {
	for text, want := range map[string]string{
		"Task order-1 is built. Merge it with /marshal merge order-1.":                          "Task order-1 is built. Merge it with [Merge order-1].",
		"task T2 has not been built yet: /marshal build T2":                                     "task T2 has not been built yet: [Build T2]",
		"Type /marshal build order-3 on the Board, then look.":                                  "Choose [Build order-3], then look.",
		"Run /marshal build again to try.":                                                      "Choose [Build] again to try.",
		"Use /marshal return order-1 <reason>, then /marshal build order-1":                     "Choose [Return order-1], then [Build order-1]",
		"There is no active goal.\nUse /marshal plan <outcome> to save what you want.":          "There is no active goal.\nChoose [Plan the work] to save what you want.",
		"raise the limit with /marshal settings manual-build-minutes <minutes>":                 "raise the limit with [Settings: manual build minutes]",
		"Run /marshal settings codex-enabled on, then reassign again":                           "Choose [Settings: codex enabled on], then reassign again",
		"Your browser could not be opened. Use /marshal web copy.":                              "Your browser could not be opened. Choose [Copy a link to the Web page].",
		"open it (/marshal web), or `/provider check codex` first":                              "open it ([Open the Web page]), or [Check codex] first",
		"Choose Ctrl+K Continue or use the Web Continue button.":                                "Choose [Continue] or use the Web Continue button.",
		"Snapshot cp-12 captured. Restore it with /rollback cp-12.":                             "Snapshot cp-12 captured. Restore it with [Go back to cp-12].",
		"Operator action: /egress allow order-1 example.com":                                    "Operator action: [Allow network for order-1 example.com]",
		"Look at /tmp/run and src/marshal/build.go, 3/4 done, and/or later":                     "Look at /tmp/run and src/marshal/build.go, 3/4 done, and/or later",
		"Revision 2 waits: press a on the Board to open Architecture, then Accept.":             "Revision 2 waits: choose [Architecture of the project], then Accept.",
		"Press w on the Board to open the Web Board, then select Accept.":                       "Choose [Open the Web page], then select Accept.",
		"Use /marshal build RUN-17/order-1 when ready.":                                         "Choose [Build order-1] when ready.",
		"To restore: /rollback cp-12 confirm sha256:ab12":                                       "To restore: [Yes, go back to cp-12]",
		"Replace this binary? Type /update install confirm v1.2.0\nOK.":                         "Replace this binary? Choose [Yes, install the update]\nOK.",
		"Type /report g confirm to open the issue form.":                                        "Choose [Yes, open a GitHub issue] to open the issue form.",
		"usage: /marshal merge <task>":                                                          "usage: /marshal merge <task>",
		"  /status                  Show the run, its tasks":                                    "  /status                  Show the run, its tasks",
		"The Marshal did not take your message. /view chat pending shows it.":                   "The Marshal did not take your message. [Show the message that was not sent] shows it.",
		"verified · /marshal close to move the target branch":                                   "verified · [Finish the run] to move the target branch",
		"fix it (/marshal build order-1), change the check (/marshal edit order-1 check <cmd>)": "fix it ([Build order-1]), change the check ([Change order-1])",
	} {
		if got, _ := plainWays(text); got != want {
			t.Errorf("%q\n got %q\nwant %q", text, got, want)
		}
	}
	if _, ways := plainWays("To restore: /rollback cp-12 confirm sha256:ab12"); len(ways) != 1 || ways[0].command != "/rollback cp-12 confirm sha256:ab12" {
		t.Errorf("the answer to a question lost its mark: %v", ways)
	}
}

// Words of the owner's own work are not Marshal's commands.
func TestOwnWordsAreNoButtons(t *testing.T) {
	for _, text := range []string{"Task order-1 (Add the /login page) is merged.", "Fix GET /status so it returns 200", "order-2: /report page and /tasks routes",
		"Add /api/login and /search", "Write /help, then /update"} {
		if got, ways := plainWays(text); got != text || len(ways) != 0 {
			t.Errorf("%q became %q", text, got)
		}
	}
}

// What the Marshal is told names buttons, and quotes of others stay.
func TestTheMarshalIsToldButtons(t *testing.T) {
	const text = "order-1 failed: run /status in the shop\nBuild it again with /marshal build order-1."
	if got := toldWays(text); got != "order-1 failed: run /status in the shop\nBuild it again with [Build order-1]." {
		t.Errorf("told %q", got)
	}
}

// A button that opens something acts at once; one that decides asks first.
func TestDecidingButtonsAsk(t *testing.T) {
	for command, opens := range map[string]bool{"/sessions": true, "/marshal web": true, "/update": true, "/marshal close": false, "/update install confirm v1.2.0": false,
		"/goal cancel": true, "/goal cancel confirm": false, "/report g confirm": false, "/view chat resolve 3": false, "/rollback cp-12 confirm sha256:ab12": false} {
		if wayOnlyOpens(command) != opens {
			t.Errorf("%s opens only: %t", command, !opens)
		}
	}
}
