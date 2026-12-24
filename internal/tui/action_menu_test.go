//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func actionTitles(w *Workspace) string {
	var titles []string
	for _, a := range w.palette.filtered {
		titles = append(titles, a.Title)
	}
	return strings.Join(titles, "|")
}

// Actions opens short, in plain words and with no command's name; "More" has the
// rest, and words in any order find an action.
func TestClickActionsIsShortAndPlain(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	for _, size := range [][2]int{{140, 40}, {80, 24}} {
		cols, rows := size[0], size[1]
		w.palette.Open()
		text := screenText(w, cols, rows)
		if n := len(w.palette.filtered); n > shortActions {
			t.Fatalf("%d actions: %s", n, actionTitles(w))
		}
		for _, want := range []string{"Actions", webPageTitle, "Conversations", changeEngine, "Settings", "Help and keys", "More…"} {
			if !strings.Contains(text, want) {
				t.Fatalf("no %q at %d:\n%s", want, cols, text)
			}
		}
		if strings.Contains(text, "/marshal") || strings.Contains(text, "/sessions") {
			t.Fatalf("a command is named:\n%s", text)
		}
		pressCell(t, w, "More…", 0)
		if !w.palette.IsOpen() || len(w.palette.filtered) <= shortActions || !strings.Contains(actionTitles(w), "Leave this terminal") {
			t.Fatalf("More shows %s", actionTitles(w))
		}
		w.palette.Close()
	}
}

func TestActionsAreFoundByPlainWords(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	for query, want := range map[string]string{
		"web": webPageTitle, "page web": webPageTitle, "sahifa": webPageTitle,
		"model": changeEngine, "modelni": changeEngine, "eski suhbat": "Conversations", "suhbatlar eski": "Conversations",
		"sozlama": "Settings", "yordam": "Help and keys", "/settings": "Settings",
	} {
		w.palette.Open()
		for _, r := range query {
			w.palette.HandleKey(KeyEvent{Type: KeyRune, Rune: r})
		}
		if len(w.palette.filtered) == 0 || w.palette.filtered[0].Title != want {
			t.Errorf("%q finds %s", query, actionTitles(w))
		}
		w.palette.Close()
	}
}

// The buttons over the message box follow the work, and one click does each.
func TestClickAButtonOverTheMessageBox(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	text := screenText(w, 120, 40)
	if !strings.Contains(text, "["+webPageTitle+"]") || !strings.Contains(text, "[Conversations]") {
		t.Fatalf("no buttons:\n%s", text)
	}
	pressCell(t, w, "["+changeEngine+"]", 0)
	if !w.marshalPickerOpen() && w.state.LastOutput == "" {
		t.Fatal("the engine button did nothing")
	}
}

func TestNextStepsFollowTheWork(t *testing.T) {
	row := func(id string, g actionGroup) PaletteAction { return PaletteAction{ID: id, Title: id, group: g} }
	web, talks, engine := row("console.web", groupOpen), row("console.sessions", groupOpen), row("console.engine", groupChange)
	for name, tc := range map[string]struct {
		rows []PaletteAction
		want string
	}{
		"a task waits":  {[]PaletteAction{row("manual.build/order-1", groupNow), web, talks, engine}, "manual.build/order-1"},
		"it is built":   {[]PaletteAction{row("manual.build/order-1", groupNow), row("manual.merge/order-1", groupNow), web}, "manual.merge/order-1"},
		"it runs":       {[]PaletteAction{row("workers.stop", groupNow), web}, "workers.stop"},
		"all is merged": {[]PaletteAction{row(finalCheckRow, groupNow), row(finishRunRow, groupNow), web}, finalCheckRow},
	} {
		steps := nextSteps(tc.rows)
		if len(steps) == 0 || steps[0].ID != tc.want || slices.ContainsFunc(steps[1:], func(a PaletteAction) bool { return a.ID == "manual.build/order-1" }) {
			t.Errorf("%s: %v", name, steps)
		}
	}
}

// What a model writes chooses only among the actions Marshal offers.
func TestAnswerNamesOnlyOfferedActions(t *testing.T) {
	rows := []PaletteAction{{ID: "console.web", Title: webPageTitle}, {ID: "manual.merge/order-1", Title: "Merge order-1", Command: "/marshal merge order-1"}}
	got := namedActions("Click [open the web page], [Merge order-2], [/marshal drop order-1] or [Merge order-1].", rows)
	if len(got) != 2 || got[0].ID != "console.web" || got[1].ID != "manual.merge/order-1" {
		t.Fatalf("named %v", got)
	}
}

func screenText(w *Workspace, cols, rows int) string {
	lines, _, _ := w.frameLinesFull(cols, rows)
	return StripANSI(strings.Join(lines, "\n"))
}

// "/" alone opens the same short list in both message boxes, and a click on a row
// runs it and leaves nothing in the box.
func TestSlashAloneShowsTheShortList(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.composer.SetText("/")
	w.refreshCompletion()
	if !w.completionOpen || len(w.completions) > shortActions || !slices.Contains(w.completions, webPageTitle) ||
		slices.ContainsFunc(w.completions, func(s string) bool { return strings.HasPrefix(s, "/") }) {
		t.Fatalf("/ shows %q", w.completions)
	}
	w.completionIndex = slices.Index(w.completions, moreActions)
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyEnter})
	if !w.palette.IsOpen() || w.composer.Text() != "" {
		t.Fatalf("open %v, box %q", w.palette.IsOpen(), w.composer.Text())
	}
	w.palette.Close()
	w.composer.SetText("/di")
	w.refreshCompletion()
	if !slices.Contains(w.completions, "/diff") {
		t.Fatalf("/di shows %q", w.completions)
	}
	w.closeCompletion()
	w.composer.SetText("")
	rows := w.slashRows(composerChat{}, "")
	if len(rows) == 0 || len(rows) > shortActions || rows[len(rows)-1].text != moreActions || rows[0].act == "" {
		t.Fatalf("the message box shows %v", rows)
	}
}

// A button in one of Marshal's messages is on the screen in one piece and takes a
// click.
func TestClickAButtonInAMessage(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	ran := recordCommands(t)
	w.setOutput("Your earlier conversation is still kept in this project: type /sessions earlier to go on with it, at any time you like.", false)
	text := screenText(w, 60, 30)
	if strings.Contains(text, "/sessions") || !strings.Contains(text, "[Go on with the earlier conversation]") {
		t.Fatalf("the message:\n%s", text)
	}
	clickLowest(t, w, "[Go on with the earlier", time.Second)
	if !slices.Equal(*ran, []string{"/sessions earlier"}) {
		t.Fatalf("ran %q", *ran)
	}
}

// A button in the sentences of a card takes a click too, also when the line is
// wrapped.
func TestClickAButtonInACard(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {64, 40}} {
		w, _ := waitingConsole(t, true)
		p := waitingManual(w, marshal.HandedIn)
		p.run.Tasks[0].OwnerCheckState = marshal.OwnerCheckFailed
		w.setMarshalPanel(p)
		ran := recordCommands(t)
		if text := screenText(w, size[0], size[1]); !strings.Contains(text, "[Build order-1]") {
			t.Fatalf("%v: no button in the card:\n%s", size, text)
		}
		row, col := cellOf(t, w, size[0], size[1], "[Build order-1]", 0)
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row, MouseColumn: col, At: time.Now().Add(time.Second)})
		// A command that is queued is seen twice: when it is given and when it runs.
		if !slices.Equal(slices.Compact(*ran), []string{"/marshal build order-1"}) {
			t.Fatalf("%v: ran %q", size, *ran)
		}
	}
}

// Two runs can have a task of one name: its button then never picks a run.
func TestOneNameForTwoTasksOpensActions(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	ran := recordCommands(t)
	w.offerWays([]way{{label: "Merge order-1", command: "/marshal merge RUN-1/order-1"}, {label: "Merge order-1", command: "/marshal merge RUN-2/order-1"}})
	for _, word := range w.wayWords() {
		word.to(t.Context(), KeyEvent{Type: KeyMouse})
		if len(*ran) != 0 || !w.palette.IsOpen() {
			t.Fatalf("ran %q, Actions open: %t", *ran, w.palette.IsOpen())
		}
		w.palette.Close()
	}
}

// Neither Actions nor the list of "/" hides what waits on the owner.
func TestActionsHideNoWaitingCard(t *testing.T) {
	w, _ := waitingConsole(t, true)
	waitingManual(w, marshal.HandedIn)
	// The answers belong to the card itself: the summary of the Board has none.
	const asks, answer = "waits on you", "n Return with a note"
	for _, size := range [][2]int{{150, 46}, {120, 40}} {
		if text := screenText(w, size[0], size[1]); !strings.Contains(text, asks) || !strings.Contains(text, answer) {
			t.Fatalf("no card:\n%s", text)
		}
		w.palette.Open()
		if text := screenText(w, size[0], size[1]); !strings.Contains(text, asks) || !strings.Contains(text, answer) || !strings.Contains(text, moreActions) {
			t.Errorf("%v: Actions hide the card:\n%s", size, text)
		}
		w.palette.Close()
		w.composer.SetText("/")
		w.refreshCompletion()
		text := screenText(w, size[0], size[1])
		if !strings.Contains(text, asks) || !strings.Contains(text, answer) || !strings.Contains(text, moreActions) || strings.Index(text, moreActions) < strings.Index(text, asks) {
			t.Errorf("%v: the list of / hides the card:\n%s", size, text)
		}
		w.composer.SetText("")
		w.refreshCompletion()
	}
}

// A click on a row of the "/" list does what the row says.
func TestClickARowOfTheSlashList(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	ran := recordCommands(t)
	w.composer.SetText("/")
	w.refreshCompletion()
	pressCell(t, w, "Conversations", 0)
	if !slices.Equal(*ran, []string{"/sessions"}) || w.composer.Text() != "" || w.completionOpen {
		t.Fatalf("ran %q, left %q", *ran, w.composer.Text())
	}
}

// The short answer to a step stands above the prompt: it hides no card, and the
// buttons beside it take the first click.
func TestStepAnswerTakesNoClickAway(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.recordCommandResult("/marshal merge order-1", "Delivered. The work is on your branch main.\nYou can set one more check in /marshal settings.", nil)
	text := screenText(w, 120, 40)
	if strings.Contains(text, "ANSWER") || !strings.Contains(text, "Delivered. The work is on your branch main. You can set one more check in [Settings].") {
		t.Fatalf("the answer:\n%s", text)
	}
	ran := recordCommands(t)
	pressCell(t, w, "["+webPageTitle+"]", 0)
	if !slices.Equal(*ran, []string{"/marshal web"}) {
		t.Fatalf("the first click ran %q", *ran)
	}
}
