package terminal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// No size breaks a reply that was cut off, a long step and the engine's own list (glass
// panics on a row that is too long), and few signs draw them too.
func TestSizesOfCutOffReplies(t *testing.T) {
	_, needs := joined()
	needs.SendAgain = func(context.Context, string, string) error { return nil }
	needs.Leave = needs.SendAgain
	long := strings.Repeat("宽 words ", 30)
	for _, cols := range []int{1, 9, 23, 30, 38, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 10, 14, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.addYou(w.main, long, nil, "")
					w.add(w.main, screen.Entry{Kind: screen.Step, Text: long, Note: long, State: screen.Done})
					w.sayCutOff(w.main, "t", true)
					w.paint()
					w.main.turn = &turn{began: true, hint: long, cancel: func() {}, todo: slices.Repeat([]ToDoStep{{long, ActivityDone}, {long, 0}}, 9)}
				})
			}
		}
	}
}

// No size breaks a long running step at any beat and the page of a copy, also with few
// signs and wide letters.
func TestSizesOfStepsAndCopies(t *testing.T) {
	_, needs := joined()
	needs.Copies.Restore = func(string) error { return nil }
	long := strings.Repeat("宽 words é ", 30)
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.main.turn = &turn{began: true, cancel: func() {}, hint: long}
					w.step(w.main, w.main.turn, "a", PastActivity{Title: long, State: ActivityStarted, Output: long})
					for beat := range 20 {
						w.beat = beat
						w.paint()
					}
					w.draft.Set(long)
					w.openCopy(SavedCopy{ID: "k", Name: long})
					w.paint()
					for _, r := range w.page.sheet.rows(max(cols-8, 2)) {
						if r.Label == "Bring it back" {
							r.do()
						}
					}
					w.paint()
				})
			}
		}
	}
}

// No size breaks a plan, a thought and a finding, folded or whole, also with few signs.
func TestSizesOfPlans(t *testing.T) {
	_, needs := joined()
	long := strings.Repeat("宽 words ", 30)
	plan := pond + "\n" + long + "\n- " + long + "\n```\n" + long + "\n```"
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able = able
					w.main.turn = &turn{began: true, cancel: func() {}, thought: plan}
					w.keepThought(w.main, w.main.turn)
					w.main.entries[0].Whole = true
					w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: long, Plan: plan, Reason: long, Choices: []QuestionChoice{{ID: "y", Label: long}}})
					w.paint()
					card := &w.main.entries[1]
					card.Whole, card.Rev = true, card.Rev+1
					w.paint()
					card.Answer, card.Rev = long, card.Rev+1
					w.add(w.main, screen.Entry{Kind: screen.Reply, Text: "Finding: high | " + long + " | " + long})
				})
			}
		}
	}
}

// No size breaks the helpers, a sign-in, a worker at its limit, the choice of a file and
// the findings of a review, also with few signs.
func TestSizesOfHelpersAndLimits(t *testing.T) {
	_, needs := joined()
	needs.SignInAt = func(context.Context, SignInPlace) <-chan StepLine { return nil }
	needs.Elsewhere = func(context.Context) ([]Talk, []string, error) { return nil, nil, nil }
	long := strings.Repeat("宽 words ", 30)
	engines, _, _ := needs.Engines(context.Background())
	for _, cols := range []int{1, 9, 23, 30, 51, 77, 100, 121} {
		for _, rows := range []int{1, 9, 14, 30, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				frame(needs, cols, rows, func(w *window) {
					w.able, w.engines = able, engines
					w.main.turn = &turn{began: true, cancel: func() {}, helpers: slices.Repeat([]ToDoStep{{long, ActivityStarted}, {long, 0}}, 5)}
					w.question(w.main, w.main.turn, Event{QuestionID: "q", Text: long, Reason: long, Choices: []QuestionChoice{{ID: "y", Label: long}}})
					w.fail(w.main, long, &Button{Title: long}, &SignInPlace{Engine: "one"})
					w.paint()
					w.openSheet(&sheet{title: long, rows: func(width int) []row {
						return w.limitRows(Run{ID: "r", State: RunFailed, Branch: "b", Limit: &UsedUp{Engine: "one", Model: true}}, width)
					}})
					w.paint()
					w.page = &page{kind: filesPage, show: -1, folder: "/", choosing: true, want: &want{title: long, button: long}}
					w.paint()
					w.page = &page{kind: conversationsPage, show: -1}
					w.paint()
					w.page.kind, w.page.want = sheetPage, nil
					w.page.sheet = &sheet{title: "x", rows: func(width int) []row { return w.reviewRows(&Review{Findings: []Finding{{long, long, "high"}}}, width) }}
				})
			}
		}
	}
}

// No size and no strange text breaks the window; nothing is wider than the
// screen (glass panics on that).
func TestSizes(t *testing.T) {
	_, needs := newWorld("garden")
	for cols := 1; cols <= 100; cols += 3 {
		for rows := 1; rows <= 30; rows += 4 {
			w := newWindow(needs, device.Attach(strings.NewReader(""), newGlass(cols, rows), cols, rows))
			w.cols, w.rows, w.web = cols, rows, "x"
			w.ctx = context.Background()
			w.draft.Insert("宽字 👩‍👩‍👧 e\u0301 " + strings.Repeat("long ", 80))
			w.files = []File{{"a", strings.Repeat("name", 30)}, {"b", "宽"}}
			k, t := w.main, &turn{cancel: func() {}}
			k.turn = t
			w.add(k, screen.Entry{Kind: screen.You, Text: "宽 question", Files: []string{"a"}})
			w.take(k, t, Event{Kind: TextPiece, Text: "# 标题\n```\ncode\there\n```\n[宽 " + strings.Repeat("宽字", 90) + "](https://example.org/" + strings.Repeat("x", 90) + ")"})
			w.take(k, t, Event{Kind: Question, Text: "Which?", Choices: []QuestionChoice{
				{ID: "1", Label: strings.Repeat("a long choice ", 20)}, {ID: "2", Label: "b"}, {ID: "3", Label: "c"}}})
			w.paint()
			w.needs.Press = func(context.Context, Button) string { return "" }
			w.fail(k, "It failed.", &Button{Title: strings.Repeat("宽 button ", 20)}, &SignInPlace{Engine: "one"})
			q := k.asking() // while it is open nothing moves
			q.Answer = "b"
			q.Rev++
			t.began, w.setup = false, strings.Repeat("宽 installing ", 20)
			w.style, w.styled = Look{Appearance: "light", StatusLine: []string{"clock", "turn", "engine", "project", "context", "limits"}}, true
			w.full, w.limits = "context 12%", strings.Repeat("宽", 60)
			w.paint()
			w.screen.Scroll(5)
			for _, kind := range []pageKind{menuPage, conversationsPage, enginesPage, filesPage} {
				w.page = &page{kind: kind, conversations: make([]Conversation, 60)}
				w.page.find.Insert(strings.Repeat("宽find", 20))
				w.paint()
			}
			long := strings.Repeat("宽 words ", 30)
			field := &editor.Text{}
			field.Set(strings.Repeat(long+"\n", 8))
			for _, f := range []*editor.Text{nil, field} {
				w.openSheet(&sheet{title: long, wide: f != nil, field: f, label: long, rows: func(width int) []row {
					deep := push(long, func() {})
					deep.Indent = 40
					rows := append(words(long, screen.Wrong, 4, width), item(long, long, nil), push(long, nil), title(long), deep, gap())
					return append(rows, lineRows(Changed{Lines: []DiffLine{{"added", 0, 1, long}, {"same", 1, 2, "\tx"}}}, width)...)
				}})
				w.paint()
				w.page.move(1)
				w.page.scroll(3)
				w.paint()
			}
			w.page, k.turn = nil, nil
			w.waiting = []Candidate{{ID: "m", Title: long, Body: long, Kind: long, Choices: []QuestionChoice{{ID: "k", Label: long}}}}
			w.paint()
			w.jobs = []*talk{{job: &job{title: long}, turn: t}, {job: &job{title: long}, turn: t}}
			w.at = w.jobs[0]
			w.paint()
			w.device.Close()
		}
	}
}

// No size breaks the replies of two models, and their buttons are there where there is room.
func TestSizesOfTwo(t *testing.T) {
	_, needs, _, _ := two()
	long := strings.Repeat("宽 words é ", 30)
	for _, cols := range []int{1, 9, 23, 30, 37, 51, 77, 100, 121} {
		t.Run(numbered("", cols), func(t *testing.T) {
			t.Parallel()
			for _, rows := range []int{1, 9, 10, 11, 30, 70} {
				for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
					frame(needs, cols, rows, func(w *window) {
						w.able = able
						w.engines, w.choice, _ = needs.Engines(context.Background())
						w.show("c2", pastOfTwo())
						tt := &turn{cancel: func() {}, since: w.now()}
						w.addYou(w.main, long, nil, "14:02")
						w.main.turn = tt
						w.asks(w.main, tt, w.present(), w.second, Both)
						for _, second := range []bool{false, true} {
							w.take(w.main, tt, Event{Kind: Activity, Second: second, Title: long, State: ActivityStarted, Output: long})
							w.take(w.main, tt, Event{Kind: ToDo, Second: second, Steps: []ToDoStep{{Text: long}}})
							w.paint()
							w.take(w.main, tt, Event{Kind: Thinking, Second: second, On: true, Text: long})
							w.paint()
						}
						w.draft.Set("x")
						w.choosing = true
						w.paint()
						if cols >= 30 && rows >= 10 {
							find := func(id string) bool {
								for y := range rows {
									for x := range cols {
										if w.frame.At(x, y) == id {
											return true
										}
									}
								}
								return false
							}
							for _, id := range []string{recipients, "to.0", "to.1", "to.2", "to.3", screen.Send, "stop"} {
								if !find(id) {
									t.Errorf("%dx%d has no %s:\n%s", cols, rows, id, frameWords(w))
								}
							}
						}
						w.draft.Set(long)
						w.paint()
						w.page = &page{kind: enginesPage, show: -1, ofSecond: true}
						w.paint()
					})
				}
			}
		})
	}
}

// No size breaks what waits, folds, stands beside or is drawn with few signs, and
// nothing is wider than the screen (glass panics on that).
func TestSizesOfWaitingAndPages(t *testing.T) {
	_, needs := joined()
	needs.Queue.List = func(context.Context, string) ([]Queued, error) { return nil, nil }
	long := strings.Repeat("宽 words ", 30)
	for _, cols := range []int{1, 2, 5, 9, 14, 23, 38, 51, 77, 100, 119, 120, 121, 140, 200} {
		for _, rows := range []int{1, 3, 6, 9, 14, 22, 29, 30, 31, 44, 70} {
			for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}} {
				for _, place := range []screen.Place{screen.Over, screen.Beside, screen.Below} {
					frame(needs, cols, rows, func(w *window) {
						w.able, w.place, w.web, w.newer = able, place, "x", long
						w.queued = []Queued{{ID: "a", Text: long, Files: []File{{Name: long}}}, {ID: "b", Text: "b", Held: true}}
						w.pasted = []string{long, strings.Repeat("a\n", 90)}
						w.results = []Run{{ID: "r", Task: Task{Title: long}}}
						w.style, w.styled = Look{StatusLine: []string{"branch", "engine", "tokens", "turn", "speed"}}, true
						w.items = map[string]string{"branch": long}
						w.tokens = Facts{TokensIn: 9999999, TokensOut: 88888, Took: time.Second}
						w.add(w.main, screen.Entry{Kind: screen.Step, Text: long, Output: strings.Repeat(long+"\n", 9), State: screen.Done})
						w.paint()
						w.main.turn = &turn{began: true, thinking: true, thought: long, cancel: func() {}}
						w.paint()
						w.openSheet(&sheet{title: long, look: func(string) {}, rows: func(int) []row {
							both := item(long, long, func() {})
							both.Side = screen.Button{ID: "s", Label: long}
							short := item("a", "", func() {})
							short.Side = screen.Button{ID: "s", Label: "Change"}
							return []row{both, short}
						}})
						w.paint()
						w.boxed = true
					})
				}
			}
		}
	}
}

// No size breaks a step with its change, the engine's list and the card of a change.
func TestSizesOfChanges(t *testing.T) {
	_, needs := joined()
	long := strings.Repeat("宽 words é ", 30)
	change := "- " + long + "\n+ " + long + "\n  " + long + "\n-\n+\n" + long
	var steps []ToDoStep
	for range 9 {
		steps = append(steps, ToDoStep{long, ActivityDone})
	}
	for _, cols := range []int{1, 9, 23, 30, 37, 51, 77, 100, 121} {
		t.Run(numbered("", cols), func(t *testing.T) {
			t.Parallel()
			for _, rows := range []int{1, 9, 30, 70} {
				for _, able := range []device.Ability{{}, {Plain: true, Few: true, Still: true}, {None: true}} {
					frame(needs, cols, rows, func(w *window) {
						w.able = able
						k := w.main
						k.turn = &turn{began: true, cancel: func() {}}
						w.step(k, k.turn, "a", PastActivity{Title: long, State: ActivityDone, Output: long, Change: change})
						k.turn.todo = steps
						w.keepToDo(k, k.turn)
						w.question(k, k.turn, Event{QuestionID: "q", Text: "X wants to change " + long + ":\n" + change, Choices: []QuestionChoice{{ID: "n", Label: "Stop", No: true}}})
						for i := range k.entries {
							w.paint()
							if e := &k.entries[i]; e.Kind != screen.Reply {
								e.Whole, e.Rev = true, e.Rev+1
							}
						}
						w.openDetails(k, k.entries[2].Key)
						w.paint()
					})
				}
			}
		})
	}
}

func TestNarrowPageButton(t *testing.T) {
	_, needs := joined()
	needs.Elsewhere = func(context.Context) ([]Talk, []string, error) {
		return nil, []string{"One folder could not be read."}, nil
	}
	s := sit(t, needs)
	s.tap("[ Conversations ]")
	s.sees("[ Conversations held outside Marshal ]")
	s.device.Resize(34, 30)
	s.gone("[ Conversations held outside Marshal ]")
	s.sees("[ Conversations held")
	s.tap("outside Marshal ]")
	s.device.Resize(100, 30)
	s.sees("One folder could not be read.")
}
