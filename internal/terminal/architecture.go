package terminal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
	"github.com/Zen1th53/marshal/internal/terminal/tree"
)

// Tree is optional. All text and errors are display words supplied by the root.
// Send handles first requests and returns a TreePlan on the planning events.
type Tree struct {
	Open       func(context.Context) (TreeState, error)
	DeferStudy func(context.Context) error
	Study      func(context.Context) <-chan Event
	Answer     func(ctx context.Context, question, choice string) error
	Choose     func(ctx context.Context, choice string) error
	Start      func(context.Context) error
	Suggest    func(ctx context.Context, feature, part string) (TreeSuggestion, error)
	Grow       func(ctx context.Context, address, feature string) error
	Map        func(ctx context.Context, revision int) (TreeMap, error)
	Join       func(ctx context.Context, run, connection string, connect bool) error
}

type TreeState struct {
	Offer  StudyOffer
	Study  *Study
	Choice string
	Plan   *TreePlan
}

type StudyOffer struct {
	Text, Study, Later string
	Show               bool
}

type Study struct {
	Summary, Choice, Leave, Ask, Why string
	Findings, Limits                 []string
}

type TreePlan struct{ Text, Start, Change string }
type TreeSuggestion struct {
	Address, Question, Yes, No, Why string
	Choices                         []QuestionChoice
}
type TreeMap struct {
	Text    string
	Parts   []QuestionChoice
	Earlier []TreeRevision
}
type TreeRevision struct {
	Revision int
	Title    string
}
type TreeCheck = tree.Check
type TreeFinding = tree.Finding
type TreeJoin struct{ ID, Text string }

const (
	architecture     = "architecture"
	treeButton       = "tree."
	uncommittedPlace = "The chosen files have changes that are in no commit yet, so a worker would not see them. Commit them first."
	stalePlace       = "This place changed. Choose it again."
)

type architectureView struct {
	TreeState
	buttons                            []func()
	planning, reconsider               bool
	joining                            map[string]string
	joiningNow                         int
	joinFailure                        map[string]string
	busy, hidden, why, breaks, editing bool
	failure, progress                  string
	cancel                             context.CancelFunc
	question                           *Event
	answering                          bool
	drawing                            *TreeMap
	growing                            bool
	part, feature                      string
	suggestion                         *TreeSuggestion
	work                               []Run
	details, dismissed                 map[string]bool
}

func (w *window) openTree() {
	w.tree = &architectureView{joining: map[string]string{}, joinFailure: map[string]string{}, details: map[string]bool{}, dismissed: map[string]bool{}}
	if w.needs.Tree.Open != nil {
		w.readTree(false)
	}
}

// Only the project that started the call can take its result.
func (w *window) treeCall(call func() error, done func()) {
	v := w.tree
	if v.busy {
		return
	}
	v.busy, v.failure = true, ""
	w.later(func() func() {
		err := call()
		return func() {
			if v != w.tree {
				return
			}
			v.busy = false
			w.moved = w.now()
			if err != nil {
				v.failure = err.Error()
				v.hidden = false
				return
			}
			done()
		}
	})
}

func (w *window) readTree(afterStudy bool) {
	v := w.tree
	var state TreeState
	w.treeCall(func() error {
		var err error
		state, err = w.needs.Tree.Open(w.ctx)
		return err
	}, func() {
		if v.planning || v.Plan != nil && !afterStudy {
			return
		}
		v.TreeState = state
		v.reconsider = afterStudy
		v.hidden = !afterStudy && !state.Offer.Show && state.Plan == nil && (state.Study == nil || state.Choice != "")
	})
}

func (w *window) treeChat() {
	if w.tree.growing {
		w.tree.why = false
	}
	w.tree.growing, w.tree.drawing = false, nil
	w.closePage()
	w.look(w.main)
	w.tree.hidden = false
	w.moved = w.now()
}

func (w *window) studyProject() {
	v, n := w.tree, w.needs.Tree
	if v.busy || n.Study == nil {
		return
	}
	w.treeChat()
	ctx, cancel := context.WithCancel(w.ctx)
	v.busy, v.cancel, v.progress, v.failure = true, cancel, "", ""
	v.why, v.breaks, v.answering = false, false, false
	w.stream(func(context.Context) {
		defer cancel()
		events := n.Study(ctx)
		for events != nil {
			select {
			case <-ctx.Done():
				events = nil
			case e, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				w.post(func() {
					if v != w.tree || v.cancel == nil {
						return
					}
					switch e.Kind {
					case Progress:
						v.progress = e.Text
					case Question:
						v.question, v.answering = &e, false
					case Answered:
						v.question = nil
					case Finished, Failed:
						v.busy, v.cancel, v.question = false, nil, nil
						v.progress, v.failure = e.Text, ""
						switch {
						case e.Stopped:
							v.progress = "Stopped."
						case e.Kind == Failed:
							v.failure, v.progress = e.Text, ""
						default:
							w.readTree(true)
						}
					}
					w.moved = w.now()
				})
				if e.Kind == Finished || e.Kind == Failed {
					return
				}
			}
		}
		w.post(func() {
			if v == w.tree && v.cancel != nil {
				v.cancel, v.busy, v.question, v.progress = nil, false, nil, "Stopped."
				w.moved = w.now()
			}
		})
	})
}

func (w *window) studyAnswer(q *Event, id string) {
	v := w.tree
	if v.answering || w.needs.Tree.Answer == nil {
		return
	}
	v.answering, v.failure = true, ""
	w.later(func() func() {
		err := w.needs.Tree.Answer(w.ctx, q.QuestionID, id)
		return func() {
			if v.question != q {
				return
			}
			v.answering = false
			if err != nil {
				v.failure = err.Error()
			} else {
				v.question = nil
			}
		}
	})
}

func (w *window) chooseTree(choice string) {
	if w.needs.Tree.Choose == nil {
		return
	}
	v := w.tree
	w.treeChat()
	w.treeCall(func() error { return w.needs.Tree.Choose(w.ctx, choice) }, func() { v.Choice, v.reconsider = choice, false })
}

func (w *window) openArchitecture() {
	v, n := w.tree, w.needs.Tree
	w.openSheet(&sheet{title: "Architecture", wide: true, rows: func(width int) []row {
		var rows []row
		if v.busy || v.planning {
			return []row{push("Architecture", func() { w.closePage(); w.look(w.main) })}
		}
		if v.Plan != nil {
			rows = append(rows, push("The first tree", w.treeChat))
		}
		if s := v.Study; s != nil {
			rows = append(rows, words(s.Summary, screen.Normal, 0, width)...)
			for _, choice := range []string{s.Choice, s.Leave} {
				r := item(choice, "", func() { w.chooseTree(choice) })
				r.Mark = v.Choice == choice
				rows = append(rows, r)
			}
			rows = append(rows, push(s.Ask, func() { w.treeChat(); v.why = true }), push("Show tree breaks", func() { w.treeChat(); v.breaks = true }), push("Study again", w.studyProject))
		} else if v.Offer.Study != "" {
			rows = append(rows, push(v.Offer.Study, w.studyProject))
		}
		if n.Map != nil {
			rows = append(rows, push("Open the map", func() { w.treeMap(0) }))
		}
		if n.Suggest != nil && n.Grow != nil && v.Plan == nil {
			rows = append(rows, push("Grow a branch", func() { w.beginGrowth("") }))
		}
		return rows
	}})
}

func (w *window) treeMap(revision int) {
	if w.tree.busy {
		return
	}
	previous := w.tree.drawing
	w.treeChat()
	w.tree.drawing = previous
	v := w.tree
	var drawing TreeMap
	w.treeCall(func() error {
		var err error
		drawing, err = w.needs.Tree.Map(w.ctx, revision)
		return err
	}, func() { v.drawing = &drawing })
}

func (w *window) beginGrowth(part string) {
	w.treeChat()
	w.again("")
	v := w.tree
	v.suggestion, v.growing, v.part, v.feature, v.failure = nil, true, part, "", ""
	v.why, v.progress = false, ""
}

func (w *window) suggestBranch(part string) {
	v := w.tree
	feature := v.feature
	var suggestion TreeSuggestion
	w.treeCall(func() error {
		var err error
		suggestion, err = w.needs.Tree.Suggest(w.ctx, feature, part)
		return err
	}, func() { v.suggestion = &suggestion })
}

func (w *window) treeMessage(m *Message) bool {
	v := w.tree
	if v == nil {
		return false
	}
	if v.growing {
		if !v.busy && v.suggestion == nil && len(m.Files) == 0 {
			v.feature = strings.Join(strings.Fields(m.Text), " ")
			w.emptyBox()
			w.suggestBranch(v.part)
		}
		return true
	}
	m.ChangePlan = v.editing
	v.editing = false
	if !v.busy && v.Plan == nil && v.drawing == nil && (v.Choice != "" || v.Study == nil && v.progress != "") {
		v.hidden = true
	}
	return false
}
