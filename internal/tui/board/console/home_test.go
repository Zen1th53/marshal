package console

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/rivo/uniseg"
)

func running() vm.Board {
	b := vm.Board{
		Screen:      vm.ScreenRunning,
		Top:         vm.TopBar{WorkMode: "auto", State: "RUNNING", Run: "Preserve whitespace in exported text"},
		NowLine:     vm.NowLine{Work: "1 building", FromYouOK: true},
		Activity:    []vm.Event{{Text: "Started the export task"}, {Text: "Plan accepted"}},
		MarshalSays: vm.MarshalSays{Text: "I found a trailing newline in the export."},
	}
	for _, name := range []string{"goal", "reqs", "design", "arch", "tasks", "build", "review", "merge"} {
		stage := vm.Stage{Name: name, State: "done"}
		switch name {
		case "build":
			stage.State, stage.Note = "current", "1/3"
		case "review", "merge":
			stage.State = "todo"
		}
		b.Plan.Stages = append(b.Plan.Stages, stage)
	}
	return b
}

var sgr = regexp.MustCompile("\x1b\\[[0-9;]+m")

func grid(t *testing.T, v View, b vm.Board) string {
	t.Helper()
	lines := v.Render(b)
	if len(lines) != v.Rows {
		t.Fatalf("height %d, want %d", len(lines), v.Rows)
	}
	for i, line := range lines {
		s := sgr.ReplaceAllString(line, "")
		if !utf8.ValidString(s) || strings.ContainsAny(s, "\n\r\t\x1b\x07\u202e") || uniseg.StringWidth(s) != v.Cols {
			t.Fatalf("invalid row %d at %dx%d", i, v.Cols, v.Rows)
		}
		lines[i] = strings.TrimRight(s, " ")
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestHome(t *testing.T) {
	idle := vm.Board{Screen: vm.ScreenReady, Top: vm.TopBar{WorkMode: "manual", State: "READY"}, NowLine: vm.NowLine{FromYouOK: true}}
	auto := running()
	decision := running()
	decision.Screen = vm.ScreenDecision
	decision.Decision = &vm.Decision{Title: "Keep the final newline?", Summary: "The text format allows both forms."}
	decision.Inbox = vm.Inbox{Count: 2, Lines: []string{"First", "Second"}}
	paused := running()
	paused.Screen = vm.ScreenPaused
	paused.Top.State = "PAUSED"
	paused.Paused = &vm.Paused{Title: "Usage limit reached", Cause: "The selected group is out of capacity.", Tasks: []vm.PausedTask{{Title: "Export", Kept: "Changes saved"}}}
	wide := idle
	wide.MarshalSays.Text = "改行を残します。 Keep cafe\u0301 and 👩‍💻 together."
	for _, tc := range []struct {
		name string
		v    View
		b    vm.Board
	}{
		{"idle-dark-48x30", View{Cols: 48, Rows: 30}, idle},
		{"idle-wide-26x9", View{Cols: 26, Rows: 9, Draft: "Keep the final newline 改行 👩‍💻"}, wide},
		{"auto-dark-80x24", View{Cols: 80, Rows: 24}, decision},
		{"auto-light-120x40", View{Cols: 120, Rows: 40, Light: true, Keys: true}, auto},
		{"paused-ascii-48x12", View{Cols: 48, Rows: 12, ASCII: true, Keys: true}, paused},
		{"paused-dark-80x24", View{Cols: 80, Rows: 24, Draft: "Keep the changes"}, paused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := grid(t, tc.v, tc.b)
			if tc.v.ASCII && len(got) != utf8.RuneCountInString(got) {
				t.Fatal("non-ASCII chrome")
			}
			file := filepath.Join("..", "..", "testdata", "board", "console", tc.name+".golden")
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestResize(t *testing.T) {
	b := running()
	b.Decision = &vm.Decision{Title: "確認 👩‍💻", Summary: strings.Repeat("長い文", 30)}
	b.MarshalSays.Text = "\x1b[2J\r\n\u202etest\x07"
	for w := 1; w <= 120; w++ {
		for _, h := range []int{1, 2, 3, 4, 6, 10, 24} {
			v := View{Cols: w, Rows: h, Keys: w%2 == 0, Draft: "abc\x1b[2J\t👩‍💻e\u0301漢字", Status: func(_ vm.Board, room int) string { return strings.Repeat("界", room) + "\n" }}
			grid(t, v, b)
		}
	}
}

func TestModeAndEvidence(t *testing.T) {
	b := running()
	v := View{Cols: 80, Rows: 16, Plain: true}
	b.Top.WorkMode = "manual"
	s := grid(t, v, b)
	if strings.Contains(s, "Goal") || strings.Contains(s, "build") || strings.Contains(s, "Plan accepted") || !strings.Contains(s, b.MarshalSays.Text) {
		t.Fatal(s)
	}
	b.Top.WorkMode = "auto"
	b.LastRun = true
	b.NowLine.Work = "Last run: closed, not delivered"
	b.Plan.Stages[7].State = "done"
	s = grid(t, v, b)
	if !strings.Contains(s, b.NowLine.Work) || strings.Contains(s, "✓ deliver") || strings.Contains(s, "checked") {
		t.Fatal(s)
	}
	b.Paused = &vm.Paused{Title: "Pause details"}
	b.Decision = &vm.Decision{Title: "Plan changed", AnswerPending: true, Binding: "private binding"}
	s = grid(t, v, b)
	if !strings.Contains(s, "Answer pending") || strings.Contains(s, "Pause details") || strings.Contains(s, "private binding") {
		t.Fatal(s)
	}
	if got := strings.TrimSpace(grid(t, v, vm.Board{})); strings.Contains(got, "Nothing waits") || strings.Contains(got, "0%") || strings.Contains(got, "manual") {
		t.Fatal(got)
	}
}

func TestStatusSlot(t *testing.T) {
	v := View{Cols: 32, Rows: 5, Status: func(b vm.Board, room int) string {
		if room != 26 {
			t.Fatalf("space for status = %d", room)
		}
		return " " + b.Top.WorkMode + "\nextra"
	}}
	b := running()
	dark := v.Render(b)
	v.Light = true
	light := v.Render(b)
	if dark[4] == light[4] || !strings.Contains(dark[4], "\x1b[1;7;") || !strings.Contains(light[4], "\x1b[1;7;") {
		t.Fatal("missing inverse focus or theme")
	}
	if !strings.Contains(grid(t, v, b), " TYPE  auto extra") {
		t.Fatal("lost custom status")
	}
}

func contextStatus(b vm.Board, _ int) string {
	return fmt.Sprintf("%d%% of %d", b.Marshal.ContextPct, b.Marshal.ContextWindow)
}

func TestIdleAndInbox(t *testing.T) {
	v := View{Cols: 48, Rows: 12}
	b := vm.Board{Top: vm.TopBar{State: "READY", WorkMode: "auto"}, NowLine: vm.NowLine{Work: "none yet", FromYouOK: true}, Marshal: vm.Marshal{ContextWindow: 8192, ContextPct: 25}}
	s := grid(t, v, b)
	if strings.Contains(s, "none yet") || strings.Contains(s, "25%") || strings.Contains(s, "8192") {
		t.Fatal(s)
	}
	v.Status = func(b vm.Board, _ int) string { return b.Top.WorkMode }
	s = grid(t, v, b)
	if strings.Contains(s, "25%") || strings.Contains(s, "8192") || !strings.HasSuffix(s, " TYPE auto\n") {
		t.Fatal("custom status excluded context")
	}
	v.Status = contextStatus
	s = grid(t, v, b)
	if strings.Count(s, "25%") != 1 || strings.Count(s, "8192") != 1 || !strings.HasSuffix(s, " TYPE 25% of 8192\n") {
		t.Fatal("expected context exactly once in the status row")
	}
	v.Status = nil
	b.Inbox = vm.Inbox{Count: 2, Lines: []string{"First item", "Second item"}}
	s = grid(t, v, b)
	if !strings.Contains(s, "1 of 2") || !strings.Contains(s, "First item") || strings.Contains(s, "Second item") || strings.Contains(s, "Nothing waits") || strings.Contains(s, "25%") {
		t.Fatal(s)
	}
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func TestInboxFallbackRedactsSecrets(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		secret string
		marker string
	}{
		{
			name:   "api-key",
			line:   "T02: allow credential sk-proj-synthetic0123456789abcdef",
			secret: "synthetic0123456789abcdef",
			marker: "[REDACTED secret]",
		},
		{
			name:   "embedded-control-token",
			line:   "T02: allow credential sk-ant-synth\x00etic0123456789abcd",
			secret: "etic0123456789abcd",
			marker: "[REDACTED secret]",
		},
		{
			name:   "bearer-token",
			line:   "allow tool curl -H 'Authorization: Bearer tok_synthetic_9876543210'",
			secret: "tok_synthetic_9876543210",
			marker: "[REDACTED secret]",
		},
		{
			name:   "credential-url",
			line:   "allow reading https://alice:synthpass99@example.test/export",
			secret: "synthpass99",
			marker: "[REDACTED secret]",
		},
		{
			name:   "board-link",
			line:   "allow network access to http://localhost:8080/?t=abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			secret: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
			marker: "?t=…",
		},
	}
	views := []struct {
		name string
		v    View
	}{
		{"plain", View{Cols: 80, Rows: 12, Plain: true}},
		{"dark", View{Cols: 80, Rows: 12}},
		{"light", View{Cols: 80, Rows: 12, Light: true}},
		{"compact", View{Cols: 16, Rows: 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dismissed := vm.Board{
				Screen:  vm.ScreenRunning,
				Top:     vm.TopBar{WorkMode: "manual", State: "RUNNING"},
				NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true},
				Inbox:   vm.Inbox{Count: 1, Lines: []string{tc.line}},
			}
			active := vm.Board{
				Screen:  vm.ScreenRunning,
				Top:     vm.TopBar{WorkMode: "manual", State: "YOUR TURN"},
				NowLine: vm.NowLine{FromYou: tc.line, FromYouOK: false},
				Inbox:   vm.Inbox{Count: 1, Lines: []string{tc.line}},
			}
			for _, vw := range views {
				for mode, b := range map[string]vm.Board{"dismissed": dismissed, "active": active} {
					raw := strings.Join(vw.v.Render(b), "\n")
					if strings.Contains(raw, tc.secret) {
						t.Fatalf("%s/%s raw output leaked secret", mode, vw.name)
					}
					stripped := grid(t, vw.v, b)
					if strings.Contains(stripped, tc.secret) {
						t.Fatalf("%s/%s stripped output leaked secret", mode, vw.name)
					}
					if vw.v.Cols >= 48 && !strings.Contains(stripped, tc.marker) {
						t.Fatalf("%s/%s missing redaction marker %q", mode, vw.name, tc.marker)
					}
					if mode == "dismissed" && strings.Contains(strings.ToLower(stripped), "waits on you") {
						t.Fatalf("%s/%s labeled dismissed inbox item as waits on you", mode, vw.name)
					}
				}
			}
		})
	}
}

func TestPromptPriorityAndOptionalSemantics(t *testing.T) {
	v := View{Cols: 80, Rows: 16, Plain: true}

	t.Run("competing-chat-and-inbox", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenRunning,
			Top:     vm.TopBar{WorkMode: "auto", State: "YOUR TURN", Run: "Export job"},
			NowLine: vm.NowLine{FromYou: vm.ChatAskedLine, FromYouOK: false, ChatAsked: true},
			Inbox:   vm.Inbox{Count: 1, Lines: []string{"allow network access to example.test"}},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, vm.ChatAskedLine) || !strings.Contains(s, "waits on you") || !strings.Contains(s, "1 in inbox") {
			t.Fatalf("missing primary chat prompt:\n%s", s)
		}
		if strings.Contains(s, "allow network access to example.test") {
			t.Fatalf("lower-priority inbox line overrode primary chat prompt:\n%s", s)
		}
	})

	t.Run("waiting-does-not-suppress-primary", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenRunning,
			Top:     vm.TopBar{WorkMode: "auto", State: "YOUR TURN", Run: "Export job"},
			Waiting: &vm.Waiting{Code: vm.WaitLease, Label: "Waiting for build slot"},
			NowLine: vm.NowLine{FromYou: vm.ChatAskedLine, FromYouOK: false, ChatAsked: true},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, vm.ChatAskedLine) || !strings.Contains(s, "waits on you") {
			t.Fatalf("waiting card suppressed primary owner prompt:\n%s", s)
		}
	})

	t.Run("readiness-plus-existing-blocker", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenRunning,
			Top:     vm.TopBar{WorkMode: "auto", State: "YOUR TURN", Run: "Export job", Inbox: 2},
			NowLine: vm.NowLine{FromYou: "changed files: keep or undo them", FromYouOK: false},
			Inbox: vm.Inbox{
				Count: 2,
				Lines: []string{"No provider is signed in.", "changed files: keep or undo them"},
				Refs:  []string{"readiness", "owner:guard"},
			},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, "changed files: keep or undo them") || !strings.Contains(s, "2 in inbox") {
			t.Fatalf("existing blocker lost behind readiness inbox entry:\n%s", s)
		}
		if strings.Contains(s, "No provider is signed in.") {
			t.Fatalf("prepended readiness blocker replaced selected owner prompt:\n%s", s)
		}
	})

	t.Run("readiness-alone-replaces-idle", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "YOUR TURN", Inbox: 1},
			NowLine: vm.NowLine{FromYou: "No provider is signed in.", FromYouOK: true},
			Inbox:   vm.Inbox{Count: 1, Lines: []string{"No provider is signed in."}, Refs: []string{"readiness"}},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, "No provider is signed in.") || !strings.Contains(s, "waits on you") {
			t.Fatalf("readiness blocker not shown as active:\n%s", s)
		}
		if strings.Contains(s, "Nothing waits on you.") {
			t.Fatalf("idle text hid readiness blocker:\n%s", s)
		}
	})

	t.Run("dismissed-inbox-stays-deferred", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenRunning,
			Top:     vm.TopBar{WorkMode: "auto", State: "RUNNING", Run: "Export job"},
			NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true},
			Inbox:   vm.Inbox{Count: 2, Lines: []string{"allow network access to example.test", "second request"}},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, "In inbox") || !strings.Contains(s, "1 of 2") || !strings.Contains(s, "allow network access to example.test") {
			t.Fatalf("dismissed inbox missing deferred presentation:\n%s", s)
		}
		if strings.Contains(strings.ToLower(s), "waits on you") || strings.Contains(s, "second request") {
			t.Fatalf("dismissed inbox mislabeled or leaked second item:\n%s", s)
		}
	})

	t.Run("manual-memory-edition-semantics", func(t *testing.T) {
		line := "keep memory MEM-IMPORT-1"
		if marshal.ManualSafeguardsOptional {
			line = "optional: " + line
		}
		active := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{FromYou: line, FromYouOK: false},
			Inbox:   vm.Inbox{Count: 1, Lines: []string{line}},
		}
		dismissed := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true},
			Inbox:   vm.Inbox{Count: 1, Lines: []string{line}},
		}
		gotActive := grid(t, v, active)
		active.Screen = vm.ScreenDecision
		active.Decision = &vm.Decision{Kind: "inbox", Title: "Allow memory MEM-IMPORT-1?", Summary: "Remember this preference."}
		active.NowLine.FromYou = active.Decision.Title
		card := grid(t, v, active)
		if !strings.Contains(card, active.Decision.Title) || !strings.Contains(card, active.Decision.Summary) ||
			strings.Contains(card, "Optional") != marshal.ManualSafeguardsOptional ||
			strings.Contains(card, "waits on you") == marshal.ManualSafeguardsOptional {
			t.Fatal("incorrect active memory card")
		}
		active.Decision.Title = "Allow memory MEM-IMPORT-10?"
		active.NowLine.FromYou = active.Decision.Title
		if strings.Contains(grid(t, v, active), "Optional") {
			t.Fatal("unrelated memory request marked optional")
		}
		gotDismissed := grid(t, v, dismissed)
		if marshal.ManualSafeguardsOptional {
			for name, s := range map[string]string{"active": gotActive, "dismissed": gotDismissed} {
				if !strings.Contains(s, "Optional") || !strings.Contains(s, line) {
					t.Fatalf("%s default Manual memory not labeled Optional:\n%s", name, s)
				}
				if strings.Contains(strings.ToLower(s), "waits on you") {
					t.Fatalf("%s default Manual memory falsely labeled waits on you:\n%s", name, s)
				}
			}
		} else {
			if !strings.Contains(gotActive, "waits on you") || !strings.Contains(gotActive, line) || strings.Contains(gotActive, "Optional") {
				t.Fatalf("governed Manual active memory missing waits on you:\n%s", gotActive)
			}
			if !strings.Contains(gotDismissed, "In inbox") || !strings.Contains(gotDismissed, line) || strings.Contains(strings.ToLower(gotDismissed), "waits on you") {
				t.Fatalf("governed Manual dismissed memory missing deferred In inbox:\n%s", gotDismissed)
			}
		}
	})
}

func TestManualActiveWorkWithoutReply(t *testing.T) {
	v := View{Cols: 80, Rows: 16, Plain: true}

	base := running()
	base.Top.WorkMode = "manual"
	base.MarshalSays.Text = ""

	for _, tc := range []struct {
		name string
		edit func(*vm.Board)
		want string
	}{
		{
			name: "building",
			edit: func(b *vm.Board) { b.NowLine.Work = "1 building · 0 reviewing" },
			want: "1 building · 0 reviewing",
		},
		{
			name: "reviewing",
			edit: func(b *vm.Board) { b.NowLine.Work = "0 building · 1 reviewing" },
			want: "0 building · 1 reviewing",
		},
		{
			name: "top-counts-fallback",
			edit: func(b *vm.Board) {
				b.NowLine.Work = ""
				b.Top.Workers, b.Top.Reviewing = 1, 2
			},
			want: "1 building · 2 reviewing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := base
			tc.edit(&b)
			b.MarshalSays = vm.MarshalSays{Text: "Previous reply.", Answered: true}
			withReply := grid(t, v, b)
			if !strings.Contains(withReply, b.MarshalSays.Text) || strings.Count(withReply, tc.want) != 1 {
				t.Fatal("answered reply obscured current work")
			}
			b.MarshalSays = vm.MarshalSays{}
			s := grid(t, v, b)
			if !strings.Contains(s, tc.want) {
				t.Fatalf("missing factual Manual work %q:\n%s", tc.want, s)
			}
			for _, forbidden := range []string{"Goal", "✓ plan", "● build", "Plan accepted", "Nothing waits on you."} {
				if strings.Contains(s, forbidden) {
					t.Fatalf("unexpected Auto or idle chrome %q in Manual home:\n%s", forbidden, s)
				}
			}
		})
	}

	t.Run("idle-manual-stays-quiet", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{Work: "none yet", FromYouOK: true},
		}
		s := grid(t, v, b)
		if !strings.Contains(s, "Nothing waits on you.") || strings.Contains(s, "none yet") {
			t.Fatalf("idle Manual home regressed:\n%s", s)
		}
	})
}

func TestStartupAndProviderDialogGuidance(t *testing.T) {
	startupNotice := "Chat is starting. Keys typed in the chat pane now are discarded."
	dialogPrompt := "provider asks whether you trust this folder. In terminal chat (F11 from the Board), choose with the keys shown."

	t.Run("ready-during-startup", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{FromYouOK: true, ChatStartup: startupNotice},
		}
		for _, v := range []View{{Cols: 48, Rows: 16, Plain: true}, {Cols: 80, Rows: 16, Plain: true}} {
			s := grid(t, v, b)
			flat := collapseSpaces(s)
			if !strings.Contains(flat, startupNotice) {
				t.Fatalf("%dx%d missing startup guidance:\n%s", v.Cols, v.Rows, s)
			}
			if strings.Contains(s, "Nothing waits on you.") {
				t.Fatalf("%dx%d hid startup guidance behind idle line:\n%s", v.Cols, v.Rows, s)
			}
		}
	})

	t.Run("startup-and-queued-message", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{FromYouOK: true, ChatStartup: startupNotice, ChatQueued: true},
		}
		s := grid(t, View{Cols: 80, Rows: 16, Plain: true}, b)
		if !strings.Contains(collapseSpaces(s), startupNotice) || !strings.Contains(s, "Message queued") {
			t.Fatalf("missing startup or queued notice:\n%s", s)
		}
		if strings.Contains(s, "Nothing waits on you.") {
			t.Fatalf("idle line shown during startup with queued message:\n%s", s)
		}
	})

	t.Run("queued-message-alone", func(t *testing.T) {
		b := vm.Board{
			Screen:  vm.ScreenReady,
			Top:     vm.TopBar{WorkMode: "manual", State: "READY"},
			NowLine: vm.NowLine{FromYouOK: true, ChatQueued: true},
		}
		s := grid(t, View{Cols: 48, Rows: 12, Plain: true}, b)
		if !strings.Contains(s, "Message queued") || strings.Contains(s, "Nothing waits on you.") {
			t.Fatalf("queued message lost or replaced by idle line:\n%s", s)
		}
	})

	t.Run("manual-action-with-provider-dialog", func(t *testing.T) {
		manualAction := "T01 is built — review or merge it"
		b := vm.Board{
			Screen: vm.ScreenRunning,
			Top:    vm.TopBar{WorkMode: "manual", State: "YOUR TURN"},
			NowLine: vm.NowLine{
				FromYou:    manualAction,
				FromYouOK:  false,
				ChatPrompt: dialogPrompt,
			},
		}
		for _, v := range []View{{Cols: 80, Rows: 16, Plain: true}, {Cols: 48, Rows: 12, Plain: true}} {
			s := grid(t, v, b)
			flat := collapseSpaces(s)
			if !strings.Contains(flat, manualAction) || !strings.Contains(s, "waits on you") {
				t.Fatalf("%dx%d missing Manual primary action:\n%s", v.Cols, v.Rows, s)
			}
			if !strings.Contains(flat, "provider asks whether you trust this folder.") || !strings.Contains(flat, "choose with the keys shown.") {
				t.Fatalf("%dx%d lost provider dialog alongside Manual action:\n%s", v.Cols, v.Rows, s)
			}
		}
	})

	t.Run("provider-dialog-not-duplicated-when-primary", func(t *testing.T) {
		b := vm.Board{
			Screen: vm.ScreenReady,
			Top:    vm.TopBar{WorkMode: "auto", State: "YOUR TURN"},
			NowLine: vm.NowLine{
				FromYou:    dialogPrompt,
				FromYouOK:  false,
				ChatPrompt: dialogPrompt,
			},
		}
		s := grid(t, View{Cols: 80, Rows: 16, Plain: true}, b)
		flat := collapseSpaces(s)
		if got := strings.Count(flat, "trust this folder"); got != 1 {
			t.Fatalf("provider dialog appeared %d times, want 1:\n%s", got, s)
		}
	})
}

func TestEmptyBackdrop(t *testing.T) {
	for _, light := range []bool{true, false} {
		v := View{Cols: 49, Rows: 16, Light: light, Status: contextStatus}
		b := vm.Board{Screen: vm.ScreenReady, NowLine: vm.NowLine{FromYouOK: true}}
		b.Marshal.ContextWindow = 100
		b.Marshal.ContextPct = 17
		visible := grid(t, v, b)
		if !strings.Contains(visible, "  · ") {
			t.Fatal("missing empty backdrop")
		}
		for y, row := range strings.Split(visible, "\n") {
			if x := strings.Index(row, "·"); x >= 0 && (x < v.Cols/2 || y < (v.Rows-3)/2 || y >= v.Rows-3) {
				t.Fatalf("backdrop outside lower right at %d,%d", x, y)
			}
		}
		for _, plain := range []bool{true, false} {
			unadorned := v
			unadorned.Plain, unadorned.ASCII = plain, !plain
			if strings.Contains(grid(t, unadorned, b), "·") {
				t.Fatal("unexpected plain or ASCII backdrop")
			}
		}
		v.HideDots = true
		hidden := grid(t, v, b)
		if strings.Contains(hidden, "·") || !strings.Contains(hidden, "17%") {
			t.Fatal(hidden)
		}
		for i, line := range strings.Split(visible, "\n") {
			if strings.Trim(line, " ·") != "" && line != strings.Split(hidden, "\n")[i] {
				t.Fatalf("changed content row %d", i)
			}
		}
		v.HideDots = false
		b.MarshalSays.Text = "Existing reply"
		if strings.Contains(grid(t, v, b), "  · ") {
			t.Fatal("dots behind chat")
		}
	}
}

func TestStructuredCardRedaction(t *testing.T) {
	const token = "sk-proj-" + "synthetic0123456789abcdef"
	for name, b := range map[string]vm.Board{
		"decision": {Decision: &vm.Decision{Title: token, Summary: token, ChangedNote: token, SelfApproval: token}},
		"paused":   {Paused: &vm.Paused{Title: token, Cause: token, Resets: token, Tasks: []vm.PausedTask{{Title: token, Kept: "saved"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, v := range []View{{Cols: 80, Rows: 16, Plain: true}, {Cols: 80, Rows: 16}, {Cols: 28, Rows: 16, Light: true}, {Cols: 48, Rows: 5}} {
				s := grid(t, v, b)
				want := 4
				if v.Rows == 5 {
					want = 1
				}
				if strings.Contains(s, "sk-proj-") || strings.Contains(s, "synthetic") || strings.Count(s, "[REDACTED secret]") != want {
					t.Fatalf("incorrect card redaction at %dx%d", v.Cols, v.Rows)
				}
			}
		})
	}
}

func TestArchitectureReviewGuidance(t *testing.T) {
	const next = "The project architecture needs your acceptance. Press w on the Board to open the Web Board, then select Accept under Architecture."
	b := vm.Board{Decision: &vm.Decision{Kind: "architecture", Title: "Architecture rev 3"}, NowLine: vm.NowLine{FromYou: next}}
	for _, light := range []bool{false, true} {
		for _, message := range []string{next, "Separate planning error"} {
			b.Chat.Error = message
			s := grid(t, View{Cols: 48, Rows: 16, Light: light}, b)
			flat := collapseSpaces(strings.ReplaceAll(s, "│", " "))
			if strings.Count(flat, next) != 1 || strings.Count(flat, message) != 1 || strings.Count(s, "needs your") != 1 {
				t.Fatal("architecture guidance repeated or separate error lost")
			}
		}
	}
	const reason = "the review server could not start"
	for _, tc := range []struct {
		name, title, from, failure string
	}{
		{"failed", "review unavailable", "The review of architecture revision 3 could not be prepared: " + reason + ". Press a on the Board to try again.", reason},
		{"separate reason", "review unavailable", "Press a on the Board to try again.", reason},
		{"preparing", "review not open yet", "The review of architecture revision 3 is being prepared (5s); press a on the Board once it is ready.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &vm.Decision{Kind: "architecture", Title: "Architecture rev 3 · " + tc.title,
				Lines: []vm.CardLine{{Label: "After Accept", Text: "Continue planning"}}}
			if tc.failure != "" {
				d.Lines = append(d.Lines, vm.CardLine{Label: "Review unavailable", Text: tc.failure})
			}
			b := vm.Board{Screen: vm.ScreenDecision, Top: vm.TopBar{WorkMode: "manual"}, Decision: d, NowLine: vm.NowLine{FromYou: tc.from}}
			for _, w := range []int{48, 80} {
				s := grid(t, View{Cols: w, Rows: 16}, b)
				flat := collapseSpaces(strings.ReplaceAll(s, "│", " "))
				if strings.Count(flat, tc.from) != 1 || strings.Count(s, "┌") != 1 || strings.Contains(strings.ToLower(s), "accept") ||
					(tc.failure != "" && strings.Count(flat, tc.failure) != 1) {
					t.Fatalf("incorrect review guidance at width %d", w)
				}
			}
		})
	}
}

func TestNonCardRedaction(t *testing.T) {
	for name, set := range map[string]func(*vm.Board, *View, string){
		"activity":        func(b *vm.Board, _ *View, s string) { b.Activity[0].Text = s },
		"reply":           func(b *vm.Board, _ *View, s string) { b.MarshalSays.Text = s },
		"chat error":      func(b *vm.Board, _ *View, s string) { b.Chat.Error = s },
		"command failure": func(b *vm.Board, _ *View, s string) { b.CommandFailure = s },
		"verification":    func(b *vm.Board, _ *View, s string) { b.NowLine.VerificationNext = s },
		"work":            func(b *vm.Board, _ *View, s string) { b.NowLine.Work = s },
		"run":             func(b *vm.Board, _ *View, s string) { b.Top.Run = s },
		"goal":            func(b *vm.Board, _ *View, s string) { b.Top.Run, b.Plan.Title = "", s },
		"stage":           func(b *vm.Board, _ *View, s string) { b.Plan.Stages[5].Note = s },
		"startup":         func(b *vm.Board, _ *View, s string) { b.NowLine.ChatStartup = s },
		"dialog":          func(b *vm.Board, _ *View, s string) { b.NowLine.ChatPrompt = s },
		"project":         func(b *vm.Board, _ *View, s string) { b.Top.Project = s },
		"engine":          func(b *vm.Board, _ *View, s string) { b.Marshal.Model = s },
		"status":          func(_ *vm.Board, v *View, s string) { v.Status = func(vm.Board, int) string { return s } },
		"draft":           func(_ *vm.Board, v *View, s string) { v.Draft = s },
		"recovery": func(b *vm.Board, _ *View, s string) {
			b.Paused = &vm.Paused{Title: "Stopped", Will: "Retry " + s}
			b.NowLine.FromYou, b.NowLine.FromYouOK = "Check "+s, false
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, v := range []View{{Plain: true}, {}, {Light: true}} {
				v.Cols, v.Rows = 96, 24
				for _, value := range []string{"ya29." + strings.Repeat("synthetic", 12), "postgres://test:" + strings.Repeat("synthetic", 12) + "@example.invalid"} {
					b := running()
					set(&b, &v, value)
					s := grid(t, v, b)
					want := 1
					if name == "recovery" {
						want = 2
					}
					raw := strings.Join(v.Render(b), "\n")
					if strings.Contains(raw, "synthetic") || strings.Contains(s, "synthetic") || strings.Count(s, "[REDACTED secret]") != want {
						t.Fatal("credential escaped masking or masked value lost")
					}
				}
			}
		})
	}
}

func TestPausedRecovery(t *testing.T) {
	for _, tc := range []struct{ name, from, will, cause string }{
		{"fixable", "Final check refused · " + marshal.FinalFixOrder, "In chat, say “" + marshal.FinalFixOrder + "” to add a Final check fix task. Press y to check the same result again.", "Missing evidence"},
		{"refused", "Final check refused · Deliver anyway / Stop", "Rerun integrated checks and ask you to confirm delivery despite the refusal.", "Missing evidence"},
		{"owner stop", "run stopped: owner stopped work", "Resume saved work.", "owner stopped work"},
		{"same guidance", "Choose how to recover", "Choose how to recover", "No capacity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := running()
			b.Screen = vm.ScreenPaused
			b.NowLine.FromYou, b.NowLine.FromYouOK = tc.from, false
			b.Paused = &vm.Paused{Title: "Paused · recovery", Cause: tc.cause, Will: tc.will}
			for _, light := range []bool{false, true} {
				for _, rows := range []int{12, 24} {
					s := grid(t, View{Cols: 48, Rows: rows, Light: light}, b)
					flat := collapseSpaces(strings.ReplaceAll(s, "│", " "))
					if strings.Count(s, "┌") != 1 || strings.Count(flat, tc.from) != 1 {
						t.Fatalf("lost selected pause guidance at height %d", rows)
					}
					if !strings.Contains(flat, strings.Fields(tc.will)[0]) {
						t.Fatal("lost recovery consequence")
					}
					if rows == 24 && (strings.Count(flat, tc.will) != 1 || strings.Count(flat, tc.cause) != 1) {
						t.Fatal("missing or duplicated pause detail")
					}
				}
			}
		})
	}
}

func TestAutoHeaderEvidence(t *testing.T) {
	for _, tc := range []struct{ run, plan, want string }{
		{"run 144061", "3 tasks", "run 144061"},
		{"", "Preserve whitespace", "Goal  Preserve whitespace"},
		{"Export text", "3 tasks", "Run  Export text"},
	} {
		b := running()
		b.Top.Run, b.Plan.Title = tc.run, tc.plan
		for _, light := range []bool{false, true} {
			s := grid(t, View{Cols: 48, Rows: 12, Light: light}, b)
			if strings.TrimSpace(strings.Split(s, "\n")[0]) != tc.want || strings.Contains(s, "3 tasks") {
				t.Fatal("incorrect goal or run identity")
			}
		}
	}
}

func TestManualConcurrentWork(t *testing.T) {
	for _, tc := range []struct {
		work                string
		building, reviewing int
		attempt             bool
		want                string
	}{
		{"1 building", 1, 0, false, "1 building"},
		{"1 building", 0, 0, false, ""},
		{"", 0, 1, true, "0 building · 1 reviewing"},
		{"none running", 0, 0, true, "Manual attempt running"},
		{"none running", 0, 0, false, ""},
	} {
		b := running()
		b.Top.WorkMode, b.Top.Workers, b.Top.Reviewing = "manual", tc.building, tc.reviewing
		b.NowLine.Work, b.ManualAttemptRunning = tc.work, tc.attempt
		for _, light := range []bool{false, true} {
			s := grid(t, View{Cols: 48, Rows: 12, Light: light}, b)
			if !strings.Contains(s, b.MarshalSays.Text) || tc.want != "" && strings.Count(s, tc.want) != 1 ||
				tc.want == "" && strings.Contains(s, tc.work) ||
				(tc.want == "Manual attempt running") != strings.Contains(s, "Manual attempt running") || strings.Contains(s, "none running") {
				t.Fatal("incorrect activity beside unanswered reply")
			}
		}
	}
}

func TestAutoStartupWithDecision(t *testing.T) {
	const notice = "Chat is starting. Keys typed in the chat pane now are discarded."
	b := running()
	b.NowLine.ChatStartup = notice
	b.Decision = &vm.Decision{Title: "Keep the changes?", Summary: strings.Repeat("Additional detail. ", 40)}
	for _, light := range []bool{false, true} {
		s := grid(t, View{Cols: 48, Rows: 12, Light: light}, b)
		for _, want := range []string{b.Top.Run, "● build", b.NowLine.Work, notice, b.Decision.Title, "›", "TYPE"} {
			if strings.Count(collapseSpaces(s), want) != 1 {
				t.Fatalf("missing or repeated %q", want)
			}
		}
	}
}
