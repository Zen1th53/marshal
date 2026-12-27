package work

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/goal"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/plan"
)

const goalKey = "goal"

// Goal is what the tasks are for.
type Goal struct {
	Orders       []string // the orders that were planned, the oldest first
	Requirements string   // what always holds; every planner, designer and worker is told
	Design       string   // the design, which the user can change; they are told it too
	DesignFor    string   // the order that the design was written for, in the user's words; may be empty
	// When the design and the review were written.
	DesignSaid, ReviewSaid time.Time `json:",omitzero"`
	Review                 *Review   // what fresh eyes found in the plan, or nil
}

func (g Goal) notes() string { return goal.Notes(g.Requirements, g.Design) }

// mostOrders is how many orders are kept.
const mostOrders = 20

// Goal returns what is kept beside the tasks.
func (h *Head) Goal() (Goal, error) {
	var g Goal
	if _, err := h.loadJSON(planKind, goalKey, &g); err != nil {
		return Goal{}, errors.New("The goal could not be read.")
	}
	return g, nil
}

// SaveNotes keeps the requirements and the design as the user has written them.
func (h *Head) SaveNotes(requirements, design string) error {
	return h.changeGoal(func(g *Goal) {
		if design = strings.TrimSpace(design); design != g.Design {
			g.DesignSaid = now()
		}
		g.Requirements, g.Design = strings.TrimSpace(requirements), design
		if g.Design == "" {
			g.DesignFor = ""
		}
	})
}

// ForgetGoal takes away the orders, the design and the review of the plan. The
// requirements and the tasks stay.
func (h *Head) ForgetGoal() error {
	return h.changeGoal(func(g *Goal) { *g = Goal{Requirements: g.Requirements} })
}

func (h *Head) changeGoal(how func(*Goal)) error {
	unlock, lockErr := h.lockWork()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	h.taskWrites.Lock()
	defer h.taskWrites.Unlock()
	g, err := h.Goal()
	if err != nil {
		return err
	}
	how(&g)
	if h.saveJSON(planKind, goalKey, g) != nil {
		return errors.New("The goal could not be saved.")
	}
	return nil
}

func (h *Head) ordered(order string) {
	if order = strings.TrimSpace(order); order == "" {
		return
	}
	_ = h.changeGoal(func(g *Goal) { // the tasks count; without it only the order is not shown
		if !slices.Contains(g.Orders, order) {
			g.Orders = append(g.Orders, order)
		}
		g.Orders = g.Orders[max(0, len(g.Orders)-mostOrders):]
		g.Review = nil // it was about another plan
	})
}

// Design lets an engine write a design for an order. When the stream ends with
// Finished and was not stopped, it is in Event.Design and in Goal.Design, in the place of
// the old one.
func (h *Head) Design(ctx context.Context, o PlanOrder) <-chan Event {
	j, err := h.newDesign(ctx, o, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newDesign(ctx context.Context, o PlanOrder, chat bool) (*job, error) {
	if strings.TrimSpace(o.Text) == "" && len(o.Files) == 0 {
		return nil, errors.New("There is no order to design yet.")
	}
	return h.begin(ctx, about{what: "design", title: oneLine(o.Text, 80), chat: chat, terms: o.Terms.in(o.Mode)}, func(ctx context.Context, j *job) Event {
		choice, err := h.chosenFor(j, Designer, o.Engine)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		g, _ := h.Goal()
		spoken := h.replyLanguage(language.Of(o.Text))
		answer, last := h.converse(ctx, j, Designer, h.needs.Folder, choice, spoken, Message{Text: goal.Design(o.Text, spoken.Ask()) + goal.Notes(g.Requirements, ""), Files: o.Files})
		if last.Kind == Failed || last.Stopped {
			return last
		}
		design := shortened(plain.Text(answer, h.named(h.needs.Folder, "")))
		if design == "" {
			return Event{Kind: Failed, Text: "The engine ended without a design."}
		}
		if err := h.changeGoal(func(g *Goal) {
			g.Design, g.DesignFor, g.DesignSaid = design, strings.TrimSpace(o.Text), j.began.UTC().Round(0)
		}); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		last.Design = design
		return last
	})
}

// ReviewPlan lets a fresh session look at the open tasks and the design before
// anything is built. What it finds is in Goal.Review. mode is as PlanOrder.Mode.
func (h *Head) ReviewPlan(ctx context.Context, engine EngineChoice, mode Mode) <-chan Event {
	j, err := h.newPlanReview(ctx, engine, Terms{Mode: mode}, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newPlanReview(ctx context.Context, engine EngineChoice, terms Terms, chat bool) (*job, error) {
	open, err := h.openTasks()
	if err != nil {
		return nil, err
	}
	g, err := h.Goal()
	if err != nil {
		return nil, err
	}
	if len(open) == 0 && g.Design == "" {
		return nil, errors.New("There is no plan to look at yet.")
	}
	if err = h.mayPlan(open); err != nil {
		return nil, err
	}
	return h.begin(ctx, about{what: "review", title: "The plan", chat: chat, terms: terms}, func(ctx context.Context, j *job) Event {
		choice, err := h.chosenFor(j, Reviewer, engine)
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		text := plan.Write(toPlan(open)) + h.toldNotes(g)
		var spoken language.Language
		if len(g.Orders) > 0 {
			spoken = language.Of(g.Orders[len(g.Orders)-1])
			if h.mayTell(time.Time{}, g.Orders...) { // nobody kept when they were given
				text = "The user's orders:\n" + strings.Join(g.Orders, "\n") + "\n\n" + text
			} else {
				spoken.First = ""
			}
		}
		j.named = h.named(h.needs.Folder, "")
		spoken = h.replyLanguage(spoken)
		answer, last := h.converse(ctx, j, Reviewer, h.needs.Folder, choice, spoken, Message{Text: goal.Look(text, spoken.Ask())})
		if last.Kind == Failed || last.Stopped {
			return last
		}
		if strings.TrimSpace(answer) == "" {
			return Event{Kind: Failed, Text: "The reviewer ended without an answer."}
		}
		r := h.found(answer, choice, last, j.named)
		if err := h.changeGoal(func(g *Goal) { g.Review, g.ReviewSaid = r, j.began.UTC().Round(0) }); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		last.Review = r
		return last
	})
}

// Replan lets an engine change the plan as the user says, for example "split the
// second task". Only open tasks are replaced; those that were begun stay.
func (h *Head) Replan(ctx context.Context, o PlanOrder) <-chan Event {
	j, err := h.newPlan(ctx, o, true, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

// replaceOpen puts new tasks in the place of the open ones, when these are still
// as the engine has seen them. A task whose title stayed keeps its ID.
func (h *Head) replaceOpen(seen []Task, list []Task, spoken language.Language) error {
	return h.changeTasks(func(tasks []Task) ([]Task, error) {
		open, err := h.openTasks()
		if err != nil {
			return nil, err
		}
		if !slices.Equal(open, seen) {
			return nil, errors.New("The task list was changed in the meantime, so the new plan was not taken over.")
		}
		left := slices.Clone(seen)
		var fresh []Task
		var ids []string // of those that are new
		for _, t := range list {
			id := newID()
			if at := slices.IndexFunc(left, func(old Task) bool { return old.Title == t.Title }); at >= 0 {
				id = left[at].ID
				left = slices.Delete(left, at, at+1)
			} else {
				ids = append(ids, id)
			}
			t.ID = id
			fresh = append(fresh, t)
		}
		h.keepLanguage(ids, spoken)
		var all []Task
		for _, t := range tasks {
			if !slices.Contains(seen, t) {
				all = append(all, t)
			}
		}
		return append(all, fresh...), nil
	})
}
