package terminal

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
	"github.com/Zen1th53/marshal/internal/terminal/tree"
)

// Tree is optional. All text and errors are display words supplied by the root.
// Send returns a TreePlan only when the lead or user requests a plan.
type Tree struct {
	Open        func(context.Context) (TreeState, error)
	DeferStudy  func(context.Context) error
	Study       func(context.Context) <-chan Event
	Answer      func(ctx context.Context, question, choice string) error
	Choose      func(ctx context.Context, version int, choice string) error
	Start       func(ctx context.Context, version int) error
	Suggest     func(ctx context.Context, feature, part string) (TreeSuggestion, error)
	Grow        func(ctx context.Context, address, feature string) error
	Map         func(ctx context.Context, revision int) (TreeMap, error)
	ChoosePlace func(ctx context.Context, run, decision, part string) error
	Join        func(ctx context.Context, run, decision, connection string, connect bool) error
	UndoJoin    func(ctx context.Context, run, decision string) error
}

type TreeState struct {
	CanPlan bool // the project can start a first tree
	Offer   StudyOffer
	Study   *Study
	Choice  string
	Plan    *TreePlan
}

type StudyOffer struct {
	Text, Study, Later string
	Show               bool
}

type Study struct {
	Version                          int
	Summary, Choice, Leave, Ask, Why string
	Findings, Limits                 []string
}

type TreePlan struct {
	Text, Start, Change string
	Version             int
}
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
	studyStopped     = "Stopped."
	treeButton       = "tree."
	uncommittedPlace = "The chosen files have changes that are in no commit yet, so a worker would not see them. Commit them first."
	stalePlace       = "This place changed. Choose it again."
)

type architectureView struct {
	TreeState
	buttons                            []func()
	planning, reconsider               bool
	joining                            map[string]joinChoice
	joiningNow                         int
	busy, hidden, why, breaks, editing bool
	failure, progress                  string
	cancel                             context.CancelFunc
	reading, refresh                   bool
	revision                           uint64
	placeRun, placeDecision            string
	questions                          []*Event
	seen                               map[string]bool
	question                           *Event
	answering                          bool
	drawing                            *TreeMap
	growing                            bool
	part, feature                      string
	suggestion                         *TreeSuggestion
	work                               []Run
	details                            map[string]bool
	dismissed                          map[string]joinChoice
}

func (w *window) openTree() {
	w.tree = &architectureView{joining: map[string]joinChoice{}, details: map[string]bool{}, dismissed: map[string]joinChoice{}}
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
	v.revision++
	v.busy, v.failure = true, ""
	w.later(func() func() {
		err := call()
		return func() {
			if v != w.tree {
				return
			}
			v.busy = false
			defer w.refreshPending()
			w.moved = w.now()
			if err != nil {
				v.failure = sentence(err)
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

// Coalesce changes during a read. A local action invalidates earlier reads.
func (w *window) refreshPending() {
	if v := w.tree; v != nil && v.refresh && !v.busy && !v.planning && !v.reading {
		w.refreshTree()
	}
}

func (w *window) refreshTree() {
	v := w.tree
	if v == nil || w.needs.Tree.Open == nil {
		return
	}
	if v.busy || v.planning || v.reading {
		v.refresh = true
		return
	}
	v.reading, v.refresh = true, false
	revision := v.revision
	w.later(func() func() {
		state, err := w.needs.Tree.Open(w.ctx)
		return func() {
			if v != w.tree {
				return
			}
			v.reading = false
			defer w.refreshPending()
			if v.revision != revision {
				v.refresh = true
				return
			}
			if err != nil {
				w.notice = sentence(err)
				return
			}
			if reflect.DeepEqual(state, v.TreeState) {
				return
			}
			if !reflect.DeepEqual(state.Plan, v.Plan) && v.editing {
				v.editing = false
				w.notice = "The plan changed. Your words are still in the box."
			}
			v.TreeState = state
			v.reconsider, v.breaks = false, false
			if !v.growing && v.drawing == nil {
				v.why = false
				v.hidden = state.Plan == nil && state.Study == nil && !state.Offer.Show
				v.failure, v.progress = "", ""
			}
			w.moved = w.now()
		}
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
	v.revision++
	v.questions = nil
	v.seen = map[string]bool{}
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
					defer w.refreshPending()
					switch e.Kind {
					case Progress:
						v.progress = e.Text
					case Question, Answered:
						if e.Withdrawn || e.Kind == Answered || e.Answer != "" {
							v.retire(e.QuestionID)
						} else if !v.seen[e.QuestionID] {
							v.seen[e.QuestionID] = true
							if v.question == nil {
								v.question = &e
							} else {
								v.questions = append(v.questions, &e)
							}
						}
					case Finished, Failed:
						v.busy, v.cancel, v.question = false, nil, nil
						v.progress, v.failure = e.Text, ""
						switch {
						case e.Stopped:
							v.progress = studyStopped
						case e.Kind == Failed:
							v.failure, v.progress = e.Text, ""
							if strings.TrimSpace(v.failure) == "" {
								v.failure = "The study could not finish."
							}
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
				defer w.refreshPending()
				v.cancel, v.busy, v.question, v.progress = nil, false, nil, studyStopped
				w.moved = w.now()
			}
		})
	})
}

func (v *architectureView) retire(id string) {
	v.seen[id] = true
	v.questions = slices.DeleteFunc(v.questions, func(q *Event) bool { return q.QuestionID == id })
	if v.question != nil && v.question.QuestionID == id {
		v.question, v.answering = nil, false
		if len(v.questions) > 0 {
			v.question, v.questions = v.questions[0], v.questions[1:]
		}
	}
}

func (w *window) studyAnswer(q *Event, id string) {
	v := w.tree
	if v.question != q {
		w.notice = noQuestion
		return
	}
	if v.answering || w.needs.Tree.Answer == nil {
		return
	}
	v.answering, v.failure = true, ""
	w.later(func() func() {
		err := w.needs.Tree.Answer(w.ctx, q.QuestionID, id)
		return func() {
			if v.question != q {
				if err != nil && w.tree == v {
					w.notice = noQuestion
				}
				return
			}
			v.answering = false
			if err != nil {
				v.failure = sentence(err)
				if v.failure == noQuestion {
					v.retire(q.QuestionID)
				}
			} else {
				v.retire(q.QuestionID)
			}
		}
	})
}

func (w *window) chooseTree(version int, choice string) {
	if w.needs.Tree.Choose == nil {
		return
	}
	v := w.tree
	w.treeChat()
	w.treeCall(func() error { return w.needs.Tree.Choose(w.ctx, version, choice) }, func() { v.Choice, v.reconsider = choice, false })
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
				r := item(choice, "", func() { w.chooseTree(s.Version, choice) })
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

func (w *window) treeMap(revision int) { w.placeMap(revision, "", "") }

func (w *window) placeMap(revision int, run, decision string) {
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
	}, func() { v.drawing, v.placeRun, v.placeDecision = &drawing, run, decision })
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
