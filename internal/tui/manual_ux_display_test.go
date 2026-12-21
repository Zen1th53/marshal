package tui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

// A new project shows a focused work-mode choice and says "choose mode" in
// the header, never Auto, until the owner picks one.
func TestHomeFirstStartWorkModeChoice(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	b := homeRunning()
	b.Top.Run, b.Top.State, b.Top.WorkMode, b.Top.ChooseWorkMode = "", "", "auto", true
	text := strings.Join(renderHome(v, b, homePrimaryOf(b, homeIn{}), 132, 24), "\n")
	for _, want := range []string{"choose mode", "From you  ", "[a/A] Auto · [m/M] Manual"} {
		if !strings.Contains(text, want) {
			t.Fatalf("home lacks %q:\n%s", want, text)
		}
	}
	if header := strings.SplitN(text, "\n", 2)[0]; strings.Contains(header, "Auto") {
		t.Fatalf("header names a mode before one was chosen: %q", header)
	}
	v.chatKeys = true
	focused := strings.Join(renderHome(v, b, homePrimaryOf(b, homeIn{}), 132, 24), "\n")
	if !strings.Contains(focused, "F11 to the Board, then [a/A] Auto · [m/M] Manual") {
		t.Fatalf("mode prompt while typing in chat: %s", focused)
	}
	v.chatKeys = false
	b.Top.ChooseWorkMode = false
	header := strings.SplitN(strings.Join(renderHome(v, b, homePrimaryOf(b, homeIn{}), 132, 24), "\n"), "\n", 2)[0]
	if !strings.Contains(header, "Auto") || strings.Contains(header, "choose mode") {
		t.Fatalf("chosen mode header %q", header)
	}
}

func TestBoardWorkModeKeysBeforeChoice(t *testing.T) {
	for _, tc := range []struct {
		key  rune
		mode marshal.WorkMode
	}{
		{'a', marshal.WorkModeAuto},
		{'A', marshal.WorkModeAuto},
		{'m', marshal.WorkModeManual},
		{'M', marshal.WorkModeManual},
	} {
		for _, screen := range []string{"Home", "Run page", "Who plans?", "Board beside chat trust prompt"} {
			t.Run(screen+"/"+string(tc.key), func(t *testing.T) {
				st, w := settingsWorkspace(t)
				ctx := t.Context()
				w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
				w.homeBoard = true
				w.endOpening()
				switch screen {
				case "Run page":
					w.openHomePage(homePageRun)
				case "Who plans?":
					w.openPicker([]pickerCand{{provider: "codex"}, {provider: "claude"}}, 0, "")
				case "Board beside chat trust prompt":
					w.dock.docked.Store(true)
					wait := chatWaitingFor(agyTrustFrame)
					if wait != chatWaitTrust {
						t.Fatal("fixture did not show a trust prompt")
					}
					w.RecordActivity(chatWaitWords("agy", wait, false, false, chatReviewAsk{}))
				}
				lines, _, _ := w.frameLines(80, 24)
				frame := StripANSI(strings.Join(lines, "\n"))
				if !strings.Contains(frame, "[a/A] Auto · [m/M] Manual") || strings.Contains(frame, "m Marshal") {
					t.Fatalf("misleading work-mode screen:\n%s", frame)
				}
				if ids := w.boardHints(boardVisual{}); slices.Contains(ids, "marshal.pick") || slices.Contains(ids, "architecture.browse") {
					t.Fatalf("conflicting footer actions: %v", ids)
				}

				c := newTypingClock(t)
				if typeOnBoard(w, c, string(tc.key), keySettle+time.Millisecond) {
					t.Fatal("the mode key exited the Board")
				}
				record, err := st.GetMarshalSettings(ctx, w.projectID)
				if err != nil || record.Revision != 1 || record.Value.WorkMode != tc.mode {
					t.Fatalf("stored mode = %q at revision %d, error %v", record.Value.WorkMode, record.Revision, err)
				}
				board := w.boardV2()
				if board.Top.ChooseWorkMode || board.Top.WorkMode != string(tc.mode) {
					t.Fatalf("Board did not apply the choice: %+v", board.Top)
				}
				if !slices.ContainsFunc(board.Activity, func(event vm.Event) bool {
					return event.Text == "Work mode set to "+string(tc.mode)+"."
				}) {
					t.Fatalf("no plain Activity confirmation: %+v", board.Activity)
				}
				if w.marshalPickerOpen() || w.pickerOpen() != (screen == "Who plans?") {
					t.Fatal("the mode key changed picker state")
				}
			})
		}
	}
}

func TestBoardWorkModeKeysAfterChoice(t *testing.T) {
	for _, key := range "aAmM" {
		t.Run(string(key), func(t *testing.T) {
			st, w := settingsWorkspace(t)
			ctx := t.Context()
			w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
			w.homeBoard = true
			w.endOpening()
			// Set Manual, then restore the default through the public settings command.
			for _, mode := range []string{"manual", "auto"} {
				if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode "+mode); err != nil {
					t.Fatal(err)
				}
			}
			w.refreshBoardSettings(ctx)
			if top := w.boardV2().Top; top.ChooseWorkMode || top.WorkMode != "auto" {
				t.Fatalf("restoring Auto left the Board at %+v", top)
			}
			architectureStarted := make(chan struct{}, 1)
			w.marshalSession().architectureStart = func(context.Context, string, string) (*app.ArchitectureReviewSession, error) {
				architectureStarted <- struct{}{}
				return nil, errors.New("fixture stopped before opening the browser")
			}
			oldCandidates := boardMarshalCandidates
			boardMarshalCandidates = func(*Workspace, context.Context) []pickerCand {
				return []pickerCand{{provider: "codex"}, {provider: "claude"}}
			}
			t.Cleanup(func() { boardMarshalCandidates = oldCandidates })

			c := newTypingClock(t)
			typeOnBoard(w, c, string(key), keySettle+time.Millisecond)
			// Since v0.9.4 ("One screen, few keys") a bare a acts only on an
			// architecture card and the Marshal picker is a Ctrl+K action:
			// with neither shown, a and m start nothing and type nothing.
			switch key {
			case 'a':
				select {
				case <-architectureStarted:
					t.Fatal("a started Architecture with no architecture card shown")
				default:
				}
				if got := w.GetUIState().LastOutput; !strings.HasPrefix(got, "a does nothing here.") {
					t.Fatalf("unexpected response: %q", got)
				}
			case 'm':
				if w.marshalPickerOpen() || w.composer.Text() != "" {
					t.Fatalf("a bare m opened the Marshal picker or typed %q", w.composer.Text())
				}
			default:
				if got := w.GetUIState().LastOutput; !strings.HasPrefix(got, string(key)+" does nothing here.") {
					t.Fatalf("unexpected response: %q", got)
				}
			}
			record, err := st.GetMarshalSettings(ctx, w.projectID)
			if err != nil || record.Revision != 2 || record.Value.WorkMode != marshal.WorkModeAuto {
				t.Fatalf("key changed the chosen mode: %+v, %v", record, err)
			}
		})
	}
}

// The settings notice keeps its audit id for the Marshal, but the chat
// shows the owner the sentence only.
func TestSettingNoticeHidesChangeID(t *testing.T) {
	text := "Settings r1: work-mode changed auto → manual by owner. Applies to next run. [settings:0695ce61f3aa:1:work-mode]"
	got := nativeChatVisibleText(text)
	if strings.Contains(got, "settings:") || strings.Contains(got, "[") || !strings.HasSuffix(got, "next run.") {
		t.Fatalf("visible notice %q", got)
	}
}

// The configured Marshal model wins over the provider's newest session,
// which may be a worker's or the provider's internal reviewer.
func TestMarshalModelPrefersConfigured(t *testing.T) {
	in := v2MarshalIn{Now: time.Now(), Probed: true,
		Chat:  v2Chat{Live: true, Provider: "codex", History: "x", Args: []string{"-m", "gpt-6.2-sol"}},
		Probe: v2Probe{Lead: "codex", HasSession: true, Session: usage.Session{Model: "gpt-6.1-sol"}}}
	if got := in.marshalModel("codex"); got != "GPT-6.2-Sol" {
		t.Fatalf("model %q", got)
	}
	in.Chat.Args = nil
	in.Probe.Session.Model = "codex-auto-review"
	if got := in.marshalModel("codex"); strings.Contains(strings.ToLower(got), "review") {
		t.Fatalf("internal reviewer shown as the Marshal: %q", got)
	}
}

// Trials: the chat launched in Auto before the owner chose Manual, then got
// the change as a fake owner turn carrying an internal hash. The chat start
// waits for the choice, and the change is never typed into the chat.
func TestChatStartWaitsForTheWorkModeChoice(t *testing.T) {
	_, w := settingsWorkspace(t)
	ctx := t.Context()
	var told []string
	w.draftTell = func(text string) { told = append(told, text) }
	started := make(chan string, 2)
	launchChatAtStartForTest = func(_ *Workspace, root string) { started <- root }
	t.Cleanup(func() { launchChatAtStartForTest = nil })
	w.startChatAfterWorkModeChoice(w.workDir)
	select {
	case <-started:
		t.Fatal("the chat started before the work mode was chosen")
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode manual"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the chat did not start after the choice")
	}
	select {
	case <-started:
		t.Fatal("the chat started twice")
	case <-time.After(200 * time.Millisecond):
	}
	// Once chosen, a launch starts the chat at once.
	w.startChatAfterWorkModeChoice(w.workDir)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("a launch after the choice did not start the chat")
	}
	brief, err := w.currentMarshalRoleBriefing(ctx, "codex")
	if err != nil || !strings.Contains(brief, "MANUAL WORK MODE") {
		t.Fatalf("the chat's briefing after the choice is not Manual: %v", err)
	}
	for _, text := range told {
		if strings.Contains(text, "work-mode") || strings.Contains(text, "settings:") {
			t.Fatalf("the work-mode change was typed into the chat: %q", text)
		}
	}
}

// Every /marshal command the Manual Marshal is briefed to suggest, and every
// one a stage reply names, is a command the Board's Manual usage lists; the
// Board's help lists the work-mode keys and the Manual commands.
func TestManualSuggestedCommandsExist(t *testing.T) {
	_, w := settingsWorkspace(t)
	ctx := t.Context()
	if _, err := w.ExecuteCommand(ctx, "/marshal settings work-mode manual"); err != nil {
		t.Fatal(err)
	}
	usage, _ := w.ExecuteCommand(ctx, "/marshal")
	if !strings.Contains(usage, "/marshal plan") {
		t.Fatalf("Manual usage = %q", usage)
	}
	brief, err := w.currentMarshalRoleBriefing(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	suggested := regexp.MustCompile(`/marshal ([a-z-]+)`)
	sources := brief + manualStageCall("merge", "order-1") + (&manualTurn{task: "order-1", step: "review"}).waiting()
	// Exclude the prose introducing the list, keeping each suggested command.
	sources = strings.ReplaceAll(sources, "The owner can type /marshal commands", "")
	for _, m := range suggested.FindAllStringSubmatch(sources, -1) {
		if !strings.Contains(usage, "/marshal "+m[1]) {
			t.Errorf("/marshal %s is suggested but the Manual usage does not list it", m[1])
		}
	}
	lines, _, _ := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}.helpOverlay(200, 1000, 0)
	help := StripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{"a/A  m/M", "when asked: Auto / Manual", "/marshal <step>", "Manual: build review return merge close"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
