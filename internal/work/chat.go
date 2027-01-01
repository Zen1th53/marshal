package work

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/bridge"
	"github.com/Zen1th53/marshal/internal/work/temporary"
	"github.com/Zen1th53/marshal/internal/work/tools"
)

// ToolStart says how an engine starts the program with this branch's tools.
type ToolStart struct {
	Name    string
	Command string
	Args    []string
}

const (
	toolsName = "marshal-work"
	toolsWord = "work-tools"
)

// ToolsFor says how the engine of one conversation gets the tools with which it orders
// work here: it plans, builds, reviews, tests and offers work for acceptance. program is
// the absolute path of this same program, which has to call ServeTools with its arguments.
// Workers and reviewers must not get these tools.
//
// What it orders runs with the engine, model, effort and permission mode of that
// conversation, which Needs.Conversation tells at each order, unless the order or the
// setting for workers names others. The user is asked before a worker starts, unless the
// mode is Free.
func (h *Head) ToolsFor(program, conversation string) (ToolStart, error) {
	h.learn()
	h.chat.Lock()
	defer h.chat.Unlock()
	d, open := h.doors[conversation]
	if open {
		if _, err := os.Stat(d.path); err != nil { // somebody has tidied it away
			d.shut()
			open = false
		}
	}
	if !open {
		path, shut, err := bridge.Listen(temporary.Make, func(ctx context.Context, in io.Reader, out io.Writer) {
			_ = h.serveChat(context.WithValue(ctx, conversationKey{}, conversation), in, out) // it ends with the engine
		})
		if err != nil {
			delete(h.doors, conversation)
			return ToolStart{}, errors.New("The chat cannot order work now, because its tools could not be started.")
		}
		d = door{path, shut}
		h.doors[conversation] = d
	}
	return ToolStart{Name: toolsName, Command: program, Args: []string{toolsWord, d.path}}, nil
}

// door is where the tools of one conversation reach this Marshal.
type door struct {
	path string
	shut func()
}

func (h *Head) closeChat() {
	h.chat.Lock()
	defer h.chat.Unlock()
	for id, d := range h.doors {
		d.shut()
		delete(h.doors, id)
	}
}

// ServeTools is the program that ToolsFor speaks of: it joins the engine with the
// Marshal that runs, until in ends. asked is false when args ask for something
// else. It needs no Connect.
func (h *Head) ServeTools(args []string, in io.Reader, out io.Writer) (asked bool, err error) {
	if len(args) != 2 || args[0] != toolsWord {
		return false, nil
	}
	return true, bridge.Join(args[1], in, out)
}

// serveChat answers the tool calls of one engine over a pair of streams.
func (h *Head) serveChat(ctx context.Context, in io.Reader, out io.Writer) error {
	held, rule, err := h.tree()
	if err != nil {
		return err
	}
	instructions := guideStart + "Use them when the user asks for such work, or asks how it is going. Do everything else yourself, also a small change or a command that the user asks you for: your own tools for files and commands are there beside these, and if you do not see them at once, look for them before you say that you have none. A worker is no way around a tool that you miss. " + guideEnd
	if held {
		instructions = guide + " " + rule
	}
	return tools.Server{Name: toolsName, Guide: instructions, Tools: h.tools()}.Serve(ctx, in, out)
}

// ToolTitle is what a window shows for the use of a tool, or empty when it is none
// of this branch.
func (h *Head) ToolTitle(tool string) string {
	for _, t := range h.toolsWith(nil) {
		if t.Name == tool {
			return t.Title
		}
	}
	return ""
}

const guideStart = "With these tools you order work in this project for the user: other engines plan, build, review and test it, each beside the user's folder on a branch of its own. "
const guide = guideStart +
	"You can edit files and run commands yourself within your permission mode. Hire workers for large or parallel tasks or when the user asks. Find the place with tree_find before changing code. For workers give work_build one head per task and the lookup reference. " + guideEnd
const guideEnd = "Order as many independent workers as the work needs. Marshal has no default limit on how many run at once and respects any limits the user sets. " +
	"Before a worker starts, the user may be asked with a card; then nothing runs until the user chooses Start. When you have started something, name the engine, the model and the permission mode that the answer tells you. " +
	"Do exactly what the user ordered and nothing beyond it: never merge, put aside, stop or drop anything that the user did not ask for. " +
	"Only the user can merge work by clicking Accept in Tasks. Work takes minutes or hours. Starting it returns at once; the user sees it in Marshal's own window. When the user orders several steps, such as build, review and then merge, give them all with the start by its arguments, and do not wait. " +
	"Work that is to begin after another piece is merged gets that piece's id as after_run and can be ordered at once: for “review it, merge it, then build the next” call work_review with then_merge, and work_build with after_run. " +
	"Use work_wait only when you have to know the result to go on. The ids are for these tools; do not tell them to the user, name the task instead. " +
	"Questions of workers are answered by the user with a click, not by you."

func (h *Head) tools() []tools.Tool {
	if h.needs.Engines == nil {
		return h.carefully(h.toolsWith(nil))
	}
	return h.carefully(h.toolsWith(h.needs.Engines()))
}

func (h *Head) toolsWith(engines []Named) []tools.Tool {
	run := tools.Argument{Name: "run", About: "The id of the piece of work, from work_status. Left out: the only one that fits."}
	engine := tools.Argument{Name: "engine", About: "The engine, only when the user named one. Left out, it is the one of this conversation, or the one that the user has set for workers."}
	for _, e := range engines {
		engine.OneOf = append(engine.OneOf, e.ID)
	}
	model := tools.Argument{Name: "model", About: "The model, only when the user named one."}
	effort := tools.Argument{Name: "effort", About: "The effort, only when the user named one."}
	reviewer := engine
	reviewer.Name, reviewer.About = "reviewer", "The engine for the review that follows, when the user named one."
	then := []tools.Argument{
		{Name: "then_review", Kind: tools.Yes, About: "Let the result be reviewed by itself. Only when the user ordered a review too."},
		reviewer,
		{Name: "then_merge", Kind: tools.Yes, About: "Ask the user to accept the result in Tasks. Only when the user ordered the merge too."},
	}
	head := tools.Argument{Name: "head", About: "One tree address from lookup, or . for the root."}
	reference := tools.Argument{Name: "reference", About: "The pinned reference returned by lookup, unchanged."}
	what := tools.Argument{Name: "order", Needed: true, About: "What is wanted, complete and in the user's language. Whoever gets it does not see this conversation."}
	with := func(own []tools.Argument, more ...tools.Argument) []tools.Argument {
		return append(append(own, engine, model, effort), more...)
	}
	return []tools.Tool{
		{Name: "work_status", Title: "Look at the work", Reads: true, Run: h.toolStatus, Arguments: []tools.Argument{
			{Name: "only", OneOf: []string{"waiting", onlyTasks, onlyWork, onlyEvents, "engines", "advice"}, About: "Only one part: what waits for the user's word or click; the whole task list; all pieces of work, the newest first; the last things that happened, the newest first; the engines and who works now; or which time limit and engine earlier work suggests, which you only tell and never apply by yourself."},
			{Name: "after", About: "Only with tasks, work or events, which come page by page: the word that the page before names for the next one."}},
			About: "Shows the task list and all pieces of work with their ids: what runs, what waits for the user, what was found, tested and merged. Call it before you answer a question about the work."},
		{Name: "work_receipt", Title: "Look up an order", Reads: true, Run: h.toolReceipt, Arguments: []tools.Argument{
			{Name: "id", Needed: true, About: "The id that the order was answered with."}},
			About: "Says what became of one order: when it started, whether it has ended and how. It also knows plans, designs, reviews and tests."},
		{Name: "work_result", Title: "Read the result", Reads: true, Run: h.toolResult, Arguments: []tools.Argument{run},
			About: "Shows all that a finished piece of work has left: the whole report, the review, what the tests printed, its branch and commit."},
		{Name: "work_plan", Title: "Plan the work", Run: h.toolPlan, Arguments: with([]tools.Argument{what, reference,
			{Name: "change", Kind: tools.Yes, About: "The order says how the open tasks of the plan are to be changed, instead of what is to be added."}}),
			About: "Splits an order into tasks and adds them to the task list. It builds nothing."},
		{Name: "work_design", Title: "Write a design", Run: h.toolDesign, Arguments: with([]tools.Argument{what}),
			About: "Lets an engine write a design for the user to read before anything is built."},
		{Name: "work_check_plan", Title: "Look at the plan with fresh eyes", Run: h.toolPlanReview, Arguments: with(nil),
			About: "Lets another engine look for what is wrong in the plan before it is built."},
		{Name: "work_task", Title: "Change the task list", Run: h.toolTask, Arguments: []tools.Argument{head, reference,
			{Name: "do", OneOf: []string{"add", "change", "drop", "claim", "release"}, Needed: true, About: "What to do with the task. Release a claimed task before sending it to a worker."},
			{Name: "task", About: "The id of the task, for all but add."},
			{Name: "title", About: "Its short title."}, {Name: "what", About: "What is to be done."}, {Name: "done", About: "How one sees that it is done."},
			{Name: "after", Kind: tools.Texts, About: "The ids of the tasks that have to be merged before this one starts; an empty list for none."},
			{Name: "files", Kind: tools.Texts, About: "The files it keeps to, relative to the project; an empty list for no limit."}},
			About: "Adds a task to the list, changes one, or takes one out. What is left out stays as it is."},
		{Name: "work_build", Title: "Start a worker", Run: h.toolBuild, Arguments: with([]tools.Argument{head, reference,
			{Name: "task", About: "The id of a task from the list."},
			{Name: "order", About: "Or, for work that is not in the list: what is to be done, complete and in the user's language. The worker does not see this conversation."},
			{Name: "after_run", About: "The id of a piece of work that has to be merged first; this one then starts by itself. Only when the user ordered it so."}}, then...),
			About: "Starts a worker for one task. For several pieces call it once for each. The user may be asked first."},
		{Name: "work_again", Title: "Send work back", Run: h.toolAgain, Arguments: with([]tools.Argument{run,
			{Name: "note", About: "What the user wants changed or added, in the user's words."},
			{Name: "findings", Kind: tools.Yes, About: "Also pass on what the review and the tests found."},
			{Name: "same", Kind: tools.Yes, About: "Open the worker's own ended session again instead of a new one. Only when the user wants to go on with that very worker."},
			{Name: "conflicts", Kind: tools.Yes, About: "Bring in the user's branch and solve the conflicts, after a merge was refused for them."}}, then...),
			About: "Lets a worker go on with work that is there: after a review, after a stop or a failure, or with another engine."},
		{Name: "work_say", Title: "Talk to a worker", Run: h.toolSay, Arguments: []tools.Argument{run,
			{Name: "text", Needed: true, About: "What the user wants to say or ask."},
			{Name: "now", Kind: tools.Yes, About: "Interrupt it at once instead of after its present answer."}},
			About: "Gives a running worker the user's words. Its answer stands in the worker's own window; work_wait and work_status show what it wrote at its end."},
		{Name: "work_review", Title: "Let work be reviewed", Run: h.toolReview, Arguments: with([]tools.Argument{run,
			{Name: "own", Kind: tools.Yes, About: "Review what is changed in the user's own folder and in no commit yet, instead of a piece of work."},
			{Name: "then_merge", Kind: tools.Yes, About: "Ask the user to accept the work after a clean review. Only when the user ordered the merge too."}}),
			About: "Lets a fresh engine session look at finished work, or at the user's own changes."},
		{Name: "work_test", Title: "Run the project's tests", Run: h.toolCheck, Arguments: []tools.Argument{run,
			{Name: "branch", Kind: tools.Yes, About: "Test the user's own branch as it is committed, instead of a piece of work."}},
			About: "Runs the project's tests on finished work, or on the user's branch after a merge."},
		{Name: "work_changes", Title: "Look at the changes", Reads: true, Run: h.toolChanges, Arguments: []tools.Argument{run},
			About: "Shows which files and lines finished work has changed."},
		{Name: "work_merge", Title: "Ask to accept the work", Run: h.toolMerge, Arguments: []tools.Argument{run},
			About: "Shows where the user can accept finished work. Only a click on Accept merges it. Only when the user ordered it."},
		{Name: "work_put_aside", Title: "Decline the work", Run: h.toolDecline, Arguments: []tools.Argument{run},
			About: "Leaves finished work out of the user's branch; its own branch stays. Only when the user ordered it."},
		{Name: "work_pause", Title: "Pause a worker", Run: h.toolPause, Arguments: []tools.Argument{run,
			{Name: "all", Kind: tools.Yes, About: "All workers."},
			{Name: "go_on", Kind: tools.Yes, About: "Let the paused worker go on instead."}},
			About: "Holds a worker without ending it, or lets it go on; it keeps its session. Only when the user ordered it."},
		{Name: "work_stop", Title: "Stop work", Run: h.toolStop, Arguments: []tools.Argument{run,
			{Name: "all", Kind: tools.Yes, About: "Stop everything that runs."}},
			About: "Stops work that runs; what it made so far is kept. Only when the user ordered it."},
		{Name: "work_wait", Title: "Wait for the work", Reads: true, Run: h.toolWait, Arguments: []tools.Argument{{Name: "run", About: "The id of a piece of work, or the one that an order was answered with."}},
			About: "Waits up to 40 seconds until nothing runs any more on the work, or it asks the user something, and says how it is. Without a run it waits for everything."},
	}
}

func choiceOf(c tools.Call) EngineChoice {
	return EngineChoice{Engine: c.Text("engine"), Model: c.Text("model"), Effort: c.Text("effort")}
}

func (h *Head) thenOf(ctx context.Context, c tools.Call) (then Then, err error) {
	then = Then{Review: c.Yes("then_review") || c.Text("reviewer") != "", Merge: c.Yes("then_merge")}
	if then.Review {
		then.Reviewer, then.Terms, err = h.termsOf(ctx, Reviewer, EngineChoice{Engine: c.Text("reviewer")}, false)
	}
	return then, err
}

// begun waits a moment, so that what fails at once is an error of the call.
func begun(ctx context.Context, j *job, err error, sentence string) (string, error) {
	if err != nil {
		return "", err
	}
	select {
	case <-j.done:
		j.mu.Lock()
		last := j.events[len(j.events)-1]
		j.mu.Unlock()
		if last.Kind == Failed {
			return "", errors.New(last.Text)
		}
		if last.Stopped && last.Text == saidNo {
			return "The user chose Not now, so nothing was started. Do not order it again unless the user asks for it.", nil
		}
	case <-time.After(2 * time.Second):
	case <-ctx.Done():
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case j.terms.ask && !j.agreed:
		sentence = "Nothing has started yet. Tell the user the worker card offers Start and Not now. Start approves this order. Avoid starting duplicate work."
	case j.what == "build" && j.ended:
		sentence = "The worker order has ended. Check work_status for its result."
	case j.what == "build" && j.paused:
		sentence = pausedWords
	case j.what == "build" && j.waits != "":
		sentence = "The worker is waiting. " + j.waits + " Do not count it as running or order it again."
	}
	if j.terms.who != "" {
		sentence += " Who does it: " + j.terms.who + "."
	}
	return sentence + " Its id is " + j.id + ".", nil
}

func (h *Head) toolStatus(_ context.Context, c tools.Call) (string, error) {
	only, after := c.Text("only"), c.Text("after")
	if after != "" && only != onlyTasks && only != onlyWork && only != onlyEvents {
		return "", errors.New("The argument after goes only with one of these as only: tasks, work, events.")
	}
	switch only {
	case "waiting":
		return h.waiting()
	case onlyTasks:
		return h.taskPage(after)
	case onlyWork:
		return h.workPage(after)
	case onlyEvents:
		return h.eventPage(after)
	case "engines":
		return h.hands(), nil
	case "advice":
		a, err := h.Advice()
		return a.MinutesWhy + "\n" + a.EngineWhy, err
	}
	return h.digest(true) // somebody asks, so the user's own changes count too
}

func (h *Head) toolReceipt(_ context.Context, c tools.Call) (string, error) {
	return h.receipt(c.Text("id"))
}

func (h *Head) toolResult(_ context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	return result(r), nil
}

func (h *Head) toolPause(_ context.Context, c tools.Call) (string, error) {
	pause := !c.Yes("go_on")
	if c.Yes("all") {
		if pause {
			return fmt.Sprintf("Paused: %d.", h.PauseAll()), nil
		}
		return fmt.Sprintf("Go on: %d.", h.ResumeAll()), nil
	}
	r, err := h.pick(c, func(r Run) bool { return r.State == Running && r.Paused != pause })
	if err != nil {
		return "", err
	}
	if pause {
		return "The worker is paused.", h.Pause(r.ID)
	}
	return "The worker goes on.", h.Resume(r.ID)
}

func (h *Head) toolPlan(ctx context.Context, c tools.Call) (string, error) {
	who, terms, err := h.termsOf(ctx, Planner, choiceOf(c), false)
	if err != nil {
		return "", err
	}
	j, err := h.newPlan(context.Background(), PlanOrder{Text: c.Text("order"), Reference: c.Text("reference"), Engine: who, Terms: terms}, c.Yes("change"), true)
	return begun(ctx, j, err, "The planning has started.")
}

func (h *Head) toolDesign(ctx context.Context, c tools.Call) (string, error) {
	who, terms, err := h.termsOf(ctx, Designer, choiceOf(c), false)
	if err != nil {
		return "", err
	}
	j, err := h.newDesign(context.Background(), PlanOrder{Text: c.Text("order"), Engine: who, Terms: terms}, true)
	return begun(ctx, j, err, "The design is being written.")
}

func (h *Head) toolPlanReview(ctx context.Context, c tools.Call) (string, error) {
	who, terms, err := h.termsOf(ctx, Reviewer, choiceOf(c), false)
	if err != nil {
		return "", err
	}
	j, err := h.newPlanReview(context.Background(), who, terms, true)
	return begun(ctx, j, err, "Fresh eyes look at the plan now.")
}

func (h *Head) toolTask(_ context.Context, c tools.Call) (string, error) {
	id := c.Text("task")
	list, err := h.TaskList()
	if err != nil {
		return "", err
	}
	at := slices.IndexFunc(list, func(p Planned) bool { return p.Task.ID == id })
	var one Planned
	switch do := c.Text("do"); {
	case do == "add":
		one.Task, err = h.AddTask(Task{Head: c.Text("head"), Reference: c.Text("reference"), Title: c.Text("title"), Do: c.Text("what"), Done: c.Text("done")})
	case at < 0:
		return "", errors.New("There is no task with this id. Call work_status for the list.")
	case do == "drop":
		return "The task is out of the list.", h.DropTask(id)
	case do == "claim" && list[at].State != TaskOpen:
		return "", errors.New("A worker is at this task or has done it already, so it cannot be claimed.")
	case do == "claim":
		return "The task is reserved in chat. Release it before sending it to a checked worker.", h.claim(id, true)
	case do == "release":
		return "The task is open for a worker again.", h.claim(id, false)
	default:
		one = list[at]
		for _, part := range []struct {
			name string
			to   *string
		}{{"head", &one.Task.Head}, {"reference", &one.Task.Reference}, {"title", &one.Task.Title}, {"what", &one.Task.Do}, {"done", &one.Task.Done}} {
			if _, given := c[part.name]; given {
				*part.to = c.Text(part.name)
			}
		}
		if one.Task != list[at].Task {
			err = h.ChangeTask(one.Task)
		}
	}
	if err != nil {
		return "", err
	}
	after, given := c.Texts("after")
	files, limited := c.Texts("files")
	if given || limited {
		if !given {
			after = one.After
		}
		if !limited {
			files = one.Files
		}
		if err := h.Arrange(one.Task.ID, after, files); err != nil {
			return "", fmt.Errorf("The task itself is saved with the id %s, but not what it waits for or keeps to: %w", one.Task.ID, err)
		}
	}
	return "The task is saved. Its id is " + one.Task.ID + ".", nil
}

func (h *Head) toolBuild(ctx context.Context, c tools.Call) (string, error) {
	o := BuildOrder{Task: Task{Do: c.Text("order")}, AfterRun: c.Text("after_run")}
	if o.AfterRun != "" {
		if _, never := h.beforeRun(o.AfterRun); never != "" {
			return "", errors.New(never)
		}
	}
	if id := c.Text("task"); id != "" {
		list, err := h.TaskList()
		if err != nil {
			return "", err
		}
		at := slices.IndexFunc(list, func(p Planned) bool { return p.Task.ID == id })
		if at < 0 {
			return "", errors.New("There is no task with this id. Call work_status for the list.")
		}
		switch list[at].State {
		case TaskRunning:
			return "", errors.New("A worker is at this task already.")
		case TaskDone:
			return "", errors.New("This task is accepted already. For more work on it use work_again.")
		}
		if list[at].Claimed {
			return "", errors.New("You have claimed this task yourself. Release it first with work_task when a worker shall do it.")
		}
		o.Task = list[at].Task
	}
	if head := c.Text("head"); head != "" {
		if o.Task.Head != "" && head != o.Task.Head {
			return "", placeChanged
		}
		o.Task.Head = head
	}
	if ref := c.Text("reference"); ref != "" {
		if o.Task.Reference != "" && ref != o.Task.Reference {
			return "", placeChanged
		}
		o.Task.Reference = ref
	}
	var err error
	if o.Engine, o.Terms, err = h.termsOf(ctx, Worker, choiceOf(c), false); err != nil {
		return "", err
	}
	if o.Then, err = h.thenOf(ctx, c); err != nil {
		return "", err
	}
	j, err := h.newBuild(context.Background(), o, true)
	return begun(ctx, j, err, "A worker has started.")
}

func (h *Head) toolAgain(ctx context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, func(r Run) bool { return r.State != Running && r.Newer == "" })
	if err != nil {
		return "", err
	}
	o := ReworkOrder{Run: r.ID, Note: c.Text("note"), Findings: c.Yes("findings"), Solve: c.Yes("conflicts"), Same: c.Yes("same"), Engine: choiceOf(c)}
	if o.Same {
		o.Engine = inOwnSession(r.Ordered, o.Engine)
	}
	if o.Engine, o.Terms, err = h.termsOf(ctx, Worker, o.Engine, o.Same); err != nil {
		return "", err
	}
	if o.Then, err = h.thenOf(ctx, c); err != nil {
		return "", err
	}
	j, err := h.newRework(context.Background(), o, true)
	return begun(ctx, j, err, "A worker goes on with the work on “"+r.Task.Title+"”.")
}

func (h *Head) toolSay(_ context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, func(r Run) bool { return r.State == Running })
	if err != nil {
		return "", err
	}
	return "The worker gets it.", h.Say(r.ID, c.Text("text"), c.Yes("now"))
}

func (h *Head) toolReview(ctx context.Context, c tools.Call) (string, error) {
	who, terms, err := h.termsOf(ctx, Reviewer, choiceOf(c), false)
	if err != nil {
		return "", err
	}
	if c.Yes("own") {
		j, err := h.newLook(context.Background(), Source{Kind: "folder", Title: "Changes in no commit yet"}, who, terms, true)
		return begun(ctx, j, err, "The review of the user's own changes has started.")
	}
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	j, err := h.newReview(context.Background(), ReviewOrder{Run: r.ID, Engine: who, Merge: c.Yes("then_merge"), Terms: terms}, true)
	return begun(ctx, j, err, "The review of “"+r.Task.Title+"” has started.")
}

func (h *Head) toolCheck(ctx context.Context, c tools.Call) (string, error) {
	if c.Yes("branch") {
		j, err := h.newCheck(context.Background(), CheckOrder{}, true)
		return begun(ctx, j, err, "The tests of the user's branch run.")
	}
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	j, err := h.newCheck(context.Background(), CheckOrder{Run: r.ID}, true)
	return begun(ctx, j, err, "The tests of “"+r.Task.Title+"” run.")
}

func (h *Head) toolChanges(ctx context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	d, err := h.Diff(ctx, r.ID)
	if err != nil {
		return "", err
	}
	return described(d), nil
}

func (h *Head) toolMerge(ctx context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	conversation, _ := ctx.Value(conversationKey{}).(string)
	if err := h.requestMerge(r, conversation, true); err != nil {
		return "", err
	}
	return "“" + r.Task.Title + "” is waiting. " + acceptInTasks, nil
}

func (h *Head) toolDecline(ctx context.Context, c tools.Call) (string, error) {
	r, err := h.pick(c, waitsForWord)
	if err != nil {
		return "", err
	}
	d, err := h.decline(ctx, r.ID, true, r.Decision)
	if err != nil {
		return "", err
	}
	if d.Branch == "" {
		return "The work was declined. Nothing of it had begun.", nil
	}
	return "The work was declined and is kept on the branch " + d.Branch + ".", nil
}

func (h *Head) toolStop(_ context.Context, c tools.Call) (string, error) {
	if c.Yes("all") {
		return fmt.Sprintf("Stopped: %d.", h.StopAll()), nil
	}
	if id := c.Text("run"); id != "" { // also its review or test
		n := 0
		for _, j := range h.running() {
			if j.run == id || j.id == id {
				j.cancel()
				n++
			}
		}
		if n == 0 {
			return "", errors.New("Nothing runs under this id.")
		}
		return "It is being stopped.", nil
	}
	jobs := h.running()
	if len(jobs) != 1 {
		return "", fmt.Errorf("%d pieces of work run. Say which one, with an id from work_status.", len(jobs))
	}
	jobs[0].cancel()
	return "It is being stopped.", nil
}

// longestWait is shorter than the time after which engines give a tool up.
var longestWait = 40 * time.Second

func (h *Head) toolWait(ctx context.Context, c tools.Call) (string, error) {
	id, end := c.Text("run"), time.After(longestWait)
	for {
		var next *job
		for _, j := range h.running() {
			j.mu.Lock()
			asks := len(j.asked) > 0 || j.paused // both need the user
			j.mu.Unlock()
			if id != "" && j.run != id && j.id != id {
				continue
			}
			if asks {
				return h.Digest()
			}
			next = j
		}
		if next == nil {
			return h.Digest()
		}
		select {
		case <-next.done:
			time.Sleep(50 * time.Millisecond) // what was ordered to follow starts now
		case <-time.After(500 * time.Millisecond):
		case <-end:
			text, err := h.Digest()
			return "The work has not ended yet.\n" + text, err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// waitsForWord is a run about which the user has not decided yet.
func waitsForWord(r Run) bool {
	return r.Branch != "" && r.Newer == "" && (r.State == RunFinished || r.State == RunStopped || r.State == RunFailed)
}

// pick finds the run a call means. Without an id it must be the only one that fits.
func (h *Head) pick(c tools.Call, fits func(Run) bool) (Run, error) {
	runs, err := h.toldRuns(true)
	if err != nil {
		return Run{}, err
	}
	if id := c.Text("run"); id != "" {
		if at := slices.IndexFunc(runs, func(r Run) bool { return r.ID == id }); at >= 0 {
			return runs[at], nil
		}
		return Run{}, errors.New("There is no work with this id. Call work_status for the list.")
	}
	var fit []Run
	for _, r := range runs {
		if fits(r) {
			fit = append(fit, r)
		}
	}
	switch len(fit) {
	case 0:
		return Run{}, errors.New("There is no work for which this can be done now.")
	case 1:
		return fit[0], nil
	}
	return Run{}, fmt.Errorf("%d pieces of work fit. Say which one, with an id from work_status; when it is not clear which one the user means, ask the user.", len(fit))
}

// described is a diff as text, without the lines of long ones.
func described(d Diff) string {
	const most = 60_000
	var b strings.Builder
	fmt.Fprintf(&b, "%d files, %d lines added, %d removed.\n", len(d.Files), d.Added, d.Removed)
	for _, f := range d.Files {
		fmt.Fprintf(&b, "\n%s: %s, +%d -%d\n", f.Path, f.Change, f.Added, f.Removed)
		for _, l := range f.Lines {
			if b.Len() > most {
				b.WriteString("(The rest is left out, because it is long.)\n")
				return b.String()
			}
			fmt.Fprintln(&b, map[string]string{"added": "+", "removed": "-"}[l.Kind]+l.Text)
		}
	}
	return b.String()
}
