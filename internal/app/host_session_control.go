package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ChooseModel) (control.SessionReply, error) {
		return h.chooseInSession(ctx, c, chattransport.Choice{Option: chattransport.OptionModel, Value: string(op.Model)})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ChooseLevel) (control.SessionReply, error) {
		return h.chooseInSession(ctx, c, chattransport.Choice{Option: chattransport.OptionLevel, Value: string(op.Level)})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ChooseMode) (control.SessionReply, error) {
		return h.chooseInSession(ctx, c, chattransport.Choice{Option: chattransport.OptionMode, Value: string(op.Mode)})
	})
	registerSessionOperation(runProviderCommand)
	registerSessionOperation(stopSessionTurn)
	registerSessionOperation(addToSessionTurn)
	registerSessionOperation(putSessionPicture)
}

const (
	// hostChoicesKind records what the owner chose in a conversation. The newest
	// record counts, and each new process gets it again.
	hostChoicesKind = "conversation.choices"

	// A new process says what it offers right after its start. hostFactsWait
	// bounds that; hostListWait bounds a list that the first report lacks.
	hostFactsWait = 30 * time.Second
	hostListWait  = 5 * time.Second
	// hostChoiceWait bounds a choice of the owner.
	hostChoiceWait = time.Minute
	// hostRunLook bounds the look whether a run is under way.
	hostRunLook = 2 * time.Second

	// agyEndedByNo is what the agy driver says for a turn that ended with a no,
	// whoever gave it.
	agyEndedByNo = "You refused; the turn ended."
)

var (
	errTurnOver   = errors.New("this turn has ended, so nothing was added to it")
	errUnfitAgent = errors.New("the agent did not confirm the mode that Marshal's rules need, so it gets no messages")
)

// hostRules are the answers Marshal gives by itself, and the modes it allows.
// The zero value leaves everything but commands as root to the owner.
type hostRules struct {
	provider  string // as the owner reads it
	root, dir string // the project, and the folder the agent works in

	ownTools []string // full names, compared as a whole

	// marshal: the Marshal's own conversation, whatever its rights.
	marshal bool

	// confined: a Marshal that must not change the project outside a run.
	confined, governed bool
	inRun              func(context.Context) bool
	safeModes          []string
	startMode          string
}

// forbids says why a mode is not allowed here, or "".
func (r hostRules) forbids(mode string) string {
	if !r.confined || r.safeModes == nil || slices.Contains(r.safeModes, mode) {
		return ""
	}
	return "The Marshal plans and does not change the project, so it has to ask first. This mode may change files without asking."
}

// ruling is Marshal's own answer to a request. The zero value leaves it to the
// owner.
type ruling struct {
	decided, allow bool
	reason         string
}

// rule answers by the rules, in this order: commands as root never run, Marshal's
// own tools always do, nobody opens the owner's credential, the Marshal stays out of Marshal's private state, and a confined Marshal changes no file of the project and
// nothing in Git. In the default edition it writes its own plan files without a
// question. The owner decides everything else.
func (r hostRules) rule(o chattransport.Observation) ruling {
	if len(o.Questions) > 0 {
		return ruling{}
	}
	ask := readHostAsk(*o.Ask)
	for _, command := range ask.commands {
		if marshal.RunsAsRoot(command, func(program string) bool { return MarshalWrapperCommands[program] }) {
			return ruling{decided: true, reason: marshal.RootCommandRefusal}
		}
	}
	if slices.Contains(r.ownTools, o.Ask.ToolName) {
		return ruling{decided: true, allow: true}
	}
	if namesOperatorFolder(ask, o.Ask.Input) {
		return ruling{decided: true, reason: marshal.OperatorFolderRefusal}
	}
	if r.marshal && r.touchesPrivateState(ask) {
		return ruling{decided: true, reason: privateStateRefusal}
	}
	if !r.confined {
		return ruling{}
	}
	git, writes := MarshalGitWrite(o.Ask.ToolName, ""), ask.widens || ask.edits && !r.planning(ask.files)
	for _, command := range ask.commands {
		git = git || MarshalGitWrite(o.Ask.ToolName, command)
	}
	for _, file := range ask.files {
		git = git || ask.edits && slices.Contains(strings.Split(filepath.ToSlash(file), "/"), ".git")
	}
	if ask.edits && !git && !writes && !r.governed && len(ask.commands) == 0 {
		return ruling{decided: true, allow: true}
	}
	if !git && (!writes || r.governed) {
		return ruling{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostRunLook)
	defer cancel()
	switch {
	case r.inRun != nil && r.inRun(ctx):
		return ruling{}
	case git:
		return ruling{decided: true, reason: "The Marshal cannot commit or change Git data outside a run."}
	}
	return ruling{decided: true, reason: "The Marshal cannot change project files outside a run."}
}

// planning reports that every file is in one of the folders where the Marshal
// keeps its plans. Without a file it does not know, which is a no.
func (r hostRules) planning(files []string) bool {
	for _, file := range files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(r.dir, file)
		}
		if !planningPath(r.root, file) {
			return false
		}
	}
	return len(files) > 0
}

// planningPath reports a full path in one of the planning folders of the project,
// also when the project was opened through a link.
func planningPath(root, file string) bool {
	roots := []string{root}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		roots = append(roots, real)
	}
	return slices.ContainsFunc(roots, func(root string) bool {
		rel, err := filepath.Rel(root, file)
		return err == nil && MarshalPlanningPath(rel)
	})
}

// hostAskDetails is what a request says about commands and files, whichever provider
// wrote it.
type hostAskDetails struct {
	commands []string
	files    []string
	edits    bool // the tool changes files
	widens   bool // it asks for the right to write more
	// summed: the input names no command, so commands has the one line that the
	// owner would see.
	summed bool
}

func readHostAsk(ask chattransport.PermissionAsk) hostAskDetails {
	var d hostAskDetails
	tool := strings.ToLower(strings.TrimSpace(ask.ToolName))
	switch tool {
	case "write", "edit", "multiedit", "notebookedit", "apply_patch", "patch", "delete", "remove", "move",
		"write_to_file", "replace_file_content", "multi_replace_file_content", "edit_file", "create_file", "write_file", "delete_file":
		d.edits = true
	}
	var input any
	if json.Unmarshal(ask.Input, &input) == nil {
		d.read("", input, 0)
		if tool == "send_command_input" {
			d.typed(input)
		}
	}
	if len(d.commands) == 0 && !d.edits {
		d.commands, d.summed = append(d.commands, ask.Summary), true
	}
	return d
}

// typed adds what agy types into a command that is running, which can be a shell.
func (d *hostAskDetails) typed(input any) {
	fields, _ := input.(map[string]any)
	for name, value := range fields {
		if text, ok := value.(string); ok && name != "toolSummary" { // that is for the owner
			d.commands = append(d.commands, text)
		}
	}
}

// read walks the input: Codex keeps its whole request inside another field.
func (d *hostAskDetails) read(name string, value any, depth int) {
	if depth > 8 {
		return
	}
	switch value := value.(type) {
	case map[string]any:
		for key, inner := range value {
			d.read(strings.ReplaceAll(strings.ToLower(key), "_", ""), inner, depth+1)
		}
	case []any:
		switch name {
		case "command", "cmd", "argv":
			words := make([]string, 0, len(value))
			for _, word := range value {
				if s, ok := word.(string); ok {
					words = append(words, s)
				}
			}
			d.commands = append(d.commands, strings.Join(words, " "))
			return
		case "write":
			d.widens = d.widens || len(value) > 0
		}
		for _, inner := range value {
			d.read(name, inner, depth+1)
		}
	case string:
		switch name {
		case "command", "cmd", "commandline", "script":
			d.commands = append(d.commands, value)
		case "filepath", "path", "notebookpath", "targetfile", "absolutepath", "movepath":
			d.files = append(d.files, value)
		case "grantroot":
			d.widens = d.widens || value != ""
		case "access":
			d.widens = d.widens || strings.Contains(strings.ToLower(value), "write")
		}
	}
}

// MarshalPlanningFolders are the folders in Marshal's own one where the Marshal
// keeps its plans and proposals.
var MarshalPlanningFolders = []string{"marshal", "proposals"}

// MarshalPlanningPath reports a path, relative to the project, that a confined
// Marshal may write.
func MarshalPlanningPath(path string) bool {
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if p == "." || strings.HasPrefix(p, "/") || p == ".." || strings.HasPrefix(p, "../") || slices.Contains(strings.Split(p, "/"), ".git") {
		return false
	}
	for _, folder := range MarshalPlanningFolders {
		prefix := statepath.DirName + "/" + folder
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// MarshalGitWrite reports a tool call that tries to commit or to change Git's
// data or history.
func MarshalGitWrite(toolName, command string) bool {
	tool := strings.ToLower(strings.TrimSpace(toolName))
	cmd := strings.ToLower(strings.TrimSpace(command))
	if cmd == "" {
		cmd = tool
	}
	if strings.Contains(cmd, ".git/") || strings.HasSuffix(cmd, "/.git") || cmd == ".git" {
		if tool == "write" || tool == "edit" || tool == "multiedit" || tool == "notebookedit" || tool == "apply_patch" || strings.Contains(cmd, "write") || strings.Contains(cmd, "rm ") || strings.Contains(cmd, "mv ") || strings.Contains(cmd, ">") {
			return true
		}
	}
	for _, sub := range []string{
		"git commit", "git add", "git push", "git reset", "git checkout",
		"git switch", "git merge", "git rebase", "git cherry-pick",
		"git revert", "git tag", "git branch -", "git stash", "git rm",
		"git mv", "git apply", "git am", "git update-ref", "git write-tree",
		"git commit-tree", "git init",
	} {
		if strings.Contains(cmd, sub) {
			return true
		}
	}
	// Match `git -C <dir> commit` and similar global flags before a mutating subcommand.
	fields := strings.Fields(cmd)
	for i := range fields {
		if fields[i] != "git" && !strings.HasSuffix(fields[i], "/git") {
			continue
		}
		for _, word := range fields[i+1:] {
			switch word {
			case "commit", "add", "push", "reset", "checkout", "merge", "rebase", "apply", "commit-tree", "update-ref":
				return true
			}
			if word == ";" || word == "&&" || word == "||" || word == "|" {
				break
			}
		}
	}
	return false
}

// MarshalWrapperCommands run another command, or code, given in their
// arguments.
var MarshalWrapperCommands = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "csh": true, "tcsh": true, "ash": true,
	"env": true, "sudo": true, "doas": true, "su": true, "xargs": true, "eval": true, "exec": true, "nohup": true, "time": true,
	"command": true, "builtin": true, "nice": true, "ionice": true, "timeout": true, "watch": true, "setsid": true, "stdbuf": true,
	"busybox": true, "toybox": true, "find": true, "fd": true, "parallel": true, "chroot": true, "nsenter": true, "unshare": true,
	"ssh": true, "sshpass": true, "docker": true, "podman": true, "kubectl": true, "flock": true, "script": true, "strace": true,
	"awk": true, "gawk": true, "mawk": true, "source": true, ".": true, "caffeinate": true, "arch": true,
}

// marshalRunActive reports a run whose work is under way.
func (r *Runtime) marshalRunActive(ctx context.Context) bool {
	service := r.Marshal()
	if service == nil {
		return false
	}
	_, run, err := service.Store.LatestMarshalRun(ctx, service.ProjectID)
	return err == nil && slices.Contains([]marshal.RunState{marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying}, run.Value.State)
}

// hostedOptions is what a conversation adds to its provider's driver.
type hostedOptions struct {
	rules hostRules
	// tell writes a line to the owner's Activity; may be nil.
	tell  func(string)
	files *MessageFiles
	// saved are the owner's choices in this conversation, launch those that came
	// with its start.
	saved, launch []chattransport.Choice
	started       startedWith
	restartLevel  startedWith
	session       func() *HostSession
	modes         func(mode string) []string // see hostLaunchModes
}

// hostedDriver is the driver of a provider with what has to hold in each of its
// processes: the owner's choices, Marshal's answers by rule, the text of the
// files a message names, and what is known about the turn.
type hostedDriver struct {
	chattransport.SessionDriver
	hostedOptions

	out   chan chattransport.Observation
	drain chan chan struct{}
	// correct takes the model that answers when the chosen one does not.
	correct chan chattransport.Observation
	closed  chan struct{} // no more events

	choosing sync.Mutex // one choice at a time

	mu     sync.Mutex
	next   uint64 // the number of the process that starts next
	named  uint64 // the process whose first event was seen
	view   chattransport.FactsView
	exited uint64
	news   chan struct{} // closed when something below it changed
	unfit  bool
	lost   error                           // why the owner's mode is not in force
	wanted map[chattransport.Option]string // the owner's
	only   map[string]chattransport.TurnID // messages that may only join this turn

	notes   []control.HostWarning
	turn    *hostedTurn
	usage   *control.UsageReading
	refused chattransport.TurnID // the turn in which Marshal said no by a rule
	why     string

	// earlier is what the provider has to be told before anything else, and
	// toldIn the message that took it along; see withEarlier.
	earlier, toldIn string
	// said are the owner's words with a No that the provider could not take, and
	// saidIn the message that took the first saidN of them along.
	said   []string
	saidIn string
	saidN  int
}

func newHostedDriver(inner chattransport.SessionDriver, generation uint64, o hostedOptions) *hostedDriver {
	d := &hostedDriver{SessionDriver: inner, hostedOptions: o, next: max(generation, 1),
		out: make(chan chattransport.Observation, 64), drain: make(chan chan struct{}), correct: make(chan chattransport.Observation), closed: make(chan struct{}),
		news: make(chan struct{}), wanted: map[chattransport.Option]string{}, only: map[string]chattransport.TurnID{}}
	for _, c := range o.saved {
		d.wanted[c.Option] = c.Value
	}
	if mode := d.wanted[chattransport.OptionMode]; d.wanted[optionSandbox] == "" && d.launchMode(mode) != nil {
		d.wanted[optionSandbox] = mode
	}
	if d.session == nil {
		d.session = func() *HostSession { return nil }
	}
	go d.pump()
	return d
}

func (d *hostedDriver) Events() <-chan chattransport.Observation { return d.out }

func (d *hostedDriver) pump() {
	defer close(d.closed)
	defer close(d.out)
	in := d.SessionDriver.Events()
	for {
		select {
		case o, ok := <-in:
			if !ok {
				return
			}
			d.pass(o)
		case o := <-d.correct:
			d.out <- o
		case done := <-d.drain:
			for more := true; more; {
				select {
				case o, ok := <-in:
					if !ok {
						return
					}
					d.pass(o)
				default:
					more = false
				}
			}
			close(done)
		}
	}
}

// catchUp returns when everything the driver has already said was read.
func (d *hostedDriver) catchUp(ctx context.Context) {
	done := make(chan struct{})
	select {
	case d.drain <- done:
	case <-d.closed:
		return
	case <-ctx.Done():
		return
	}
	select {
	case <-done:
	case <-d.closed:
	}
}

func (d *hostedDriver) changedLocked() {
	close(d.news)
	d.news = make(chan struct{})
}

// pass handles one step of the provider and hands it on.
func (d *hostedDriver) pass(o chattransport.Observation) {
	if o.Facts != nil {
		facts := *o.Facts
		facts.Mode.List = slices.Clone(facts.Mode.List)
		for i := range facts.Mode.List {
			facts.Mode.List[i].Forbidden = d.rules.forbids(facts.Mode.List[i].ID)
		}
		o.Facts = &facts
	}
	if o.Ask != nil {
		rules := d.rules
		if b := d.bridged(); b != nil {
			rules.ownTools = b.ownTools()
		}
		if r := rules.rule(o); r.decided {
			d.answer(o, r)
			return
		}
	}
	o = d.withoutFirstModel(o)
	d.mu.Lock()
	if d.view.Apply(o) {
		d.changedLocked()
	}
	d.followTurnLocked(&o)
	d.followEarlierLocked(o)
	if e := o.Event; e != nil {
		if e.Kind == chattransport.EventExit {
			d.exited = max(d.exited, o.Generation)
			d.changedLocked()
		}
		if e.Kind == chattransport.EventText && e.Text == agyEndedByNo && d.why != "" && d.refused == o.Turn {
			event := *e
			event.Text = "Marshal refused this: " + d.why + " The turn ended."
			o.Event = &event
		}
		if e.Kind == chattransport.EventError && e.Text == acp.CodexRefused && d.why != "" && d.refused == o.Turn {
			event := *e
			event.Text = "Marshal refused this: " + d.why + " " + acp.CodexNoEndsAll
			o.Event = &event
		}
	}
	d.mu.Unlock()
	d.out <- o
}

// answer gives Marshal's own answer. The driver may need its stream read while
// it takes one.
func (d *hostedDriver) answer(o chattransport.Observation, r ruling) {
	if !r.allow {
		d.mu.Lock()
		d.refused, d.why = o.Turn, r.reason
		d.noteLocked("rule-refused", r.reason, chattransport.OneLine(o.Ask.Summary, 160), "")
		d.mu.Unlock()
		if d.tell != nil && r.reason == marshal.RootCommandRefusal {
			d.tell(r.reason)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hostFactsWait)
		defer cancel()
		_ = d.SessionDriver.Decide(ctx, *o.Ask, chattransport.Decision{Allow: r.allow, Message: r.reason})
		if session := d.session(); session != nil && !r.allow {
			session.publish()
		}
	}()
}

func (d *hostedDriver) Decide(ctx context.Context, ask chattransport.PermissionAsk, answer chattransport.Decision) error {
	d.ownerAnswers(ask.ID)
	if !answer.Allow {
		d.mu.Lock()
		d.refused, d.why = "", "" // now it was the owner
		d.mu.Unlock()
	}
	if answer.Allow || !d.Capabilities().NoWithoutWords {
		return d.SessionDriver.Decide(ctx, ask, answer)
	}
	// Kept first: the No can end the turn, and the next message goes out at once.
	forget := d.keepSaid(ask, answer.Words)
	err := d.SessionDriver.Decide(ctx, ask, answer)
	if err != nil {
		forget()
	}
	return err
}

func (d *hostedDriver) Answer(ctx context.Context, ask chattransport.PermissionAsk, answers []chattransport.Answer) error {
	d.ownerAnswers(ask.ID)
	return chattransport.AnswerQuestions(ctx, d.SessionDriver, ask, answers)
}

// noteLocked keeps the newest note of a kind for the owner.
func (d *hostedDriver) noteLocked(kind, reason, reading, suggestion string) {
	d.dropNoteLocked(kind)
	d.notes = append(d.notes, control.HostWarning{Rule: control.Ref(kind), Reason: control.Text(reason), Reading: reading, Suggestion: control.Text(suggestion)})
}

func (d *hostedDriver) dropNoteLocked(kind string) {
	d.notes = slices.DeleteFunc(d.notes, func(w control.HostWarning) bool { return w.Rule == control.Ref(kind) })
}

func (d *hostedDriver) Start(ctx context.Context, s chattransport.Session) error {
	d.keepMode(&s)
	if err := d.SessionDriver.Start(ctx, s); err != nil {
		return err
	}
	return d.settle(ctx)
}

func (d *hostedDriver) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	d.keepMode(nil)
	if err := d.SessionDriver.Resume(ctx, ref); err != nil {
		return err
	}
	return d.settle(ctx)
}

// ownerLevel returns a choice only while the provider still reports it.
func (d *hostedDriver) ownerLevel() startedWith {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, _ := d.view.Facts()
	if level := d.wanted[chattransport.OptionLevel]; level != "" && level == f.Level.Current {
		return startedWith{model: f.Model.Current, level: level}
	}
	return startedWith{}
}

// settle makes the choices again in a process that has just started. A choice
// that is gone leaves the agent's own with a note; only a mode the rules need
// holds the conversation back.
func (d *hostedDriver) settle(ctx context.Context) error {
	d.choosing.Lock()
	defer d.choosing.Unlock()
	d.mu.Lock()
	generation := d.next
	d.next++
	d.unfit, d.lost = false, nil
	restart := d.restartLevel
	d.restartLevel = startedWith{}
	choices := map[chattransport.Option]string{}
	launch := d.launch
	if b := d.bridged(); b != nil {
		launch = b.choices()
	}
	for _, c := range launch {
		choices[c.Option] = c.Value
	}
	if d.wanted[chattransport.OptionModel] != "" {
		delete(choices, chattransport.OptionLevel) // it was the level of the other model
	}
	for option, value := range d.wanted {
		choices[option] = value
	}
	if restart.level != "" && choices[chattransport.OptionLevel] == "" {
		choices[chattransport.OptionLevel] = restart.level
	} else {
		restart = startedWith{}
	}
	d.mu.Unlock()
	choices[chattransport.OptionMode] = d.settledMode(choices[chattransport.OptionMode])
	if delete(choices, optionSandbox); choices[chattransport.OptionMode] == "" {
		delete(choices, chattransport.OptionMode)
	}
	needsMode := d.rules.confined && d.rules.startMode != ""
	if mode := choices[chattransport.OptionMode]; needsMode && (mode == "" || d.rules.forbids(mode) != "") {
		choices[chattransport.OptionMode] = d.rules.startMode
	}
	if len(choices) == 0 {
		return nil
	}
	first, cancel := context.WithTimeout(ctx, hostFactsWait)
	defer cancel()
	d.await(first, generation, func(chattransport.Facts) bool { return true })
	for _, option := range []chattransport.Option{chattransport.OptionModel, chattransport.OptionLevel, chattransport.OptionMode} {
		value := choices[option]
		if value == "" {
			continue
		}
		wait, cancel := context.WithTimeout(ctx, hostListWait)
		facts := d.await(wait, generation, func(f chattransport.Facts) bool { return currentChoice(f, option) == value || choiceListed(f, option) })
		cancel()
		carry := option == chattransport.OptionLevel && restart.level != ""
		if carry && restart.model != "" && facts.Model.Current != restart.model {
			continue
		}
		if currentChoice(facts, option) != value {
			facts = d.choose(ctx, generation, chattransport.Choice{Option: option, Value: value})
		}
		if carry && facts.Level.Current == value {
			d.mu.Lock()
			d.wanted[option] = value
			d.mu.Unlock()
		}
		d.noteChoice(option, value, currentChoice(facts, option))
		if option == chattransport.OptionModel {
			d.correctModel(ctx, generation, value, facts.Model.Current)
		}
		if now := currentChoice(facts, option); option == chattransport.OptionMode && needsMode && (now == "" || d.rules.forbids(now) != "") {
			d.mu.Lock()
			d.unfit = true
			d.mu.Unlock()
			return chattransport.Refuse(errUnfitAgent)
		} else if option == chattransport.OptionMode {
			if d.modeLost(value, now) != nil {
				// The provider can say it a moment after it took the choice.
				wait, cancel := context.WithTimeout(ctx, hostListWait)
				now = currentChoice(d.await(wait, generation, func(f chattransport.Facts) bool { return currentChoice(f, option) == value }), option)
				cancel()
				d.noteChoice(option, value, now)
			}
			if lost := d.modeLost(value, now); lost != nil {
				d.mu.Lock()
				d.lost = lost
				d.mu.Unlock()
				return chattransport.Refuse(lost)
			}
		}
	}
	return nil
}

func (d *hostedDriver) choose(ctx context.Context, generation uint64, c chattransport.Choice) chattransport.Facts {
	ctx, cancel := context.WithTimeout(ctx, hostChoiceWait)
	defer cancel()
	if d.present(generation).Offers(c) == nil && chattransport.Configure(ctx, d.SessionDriver, c) == nil {
		d.catchUp(ctx)
	}
	return d.present(generation)
}

func (d *hostedDriver) present(generation uint64) chattransport.Facts {
	d.mu.Lock()
	defer d.mu.Unlock()
	if facts, of := d.view.Facts(); of == generation {
		return facts
	}
	return chattransport.Facts{}
}

// await returns the facts of a process once they are enough, or those there are
// when ctx or the process ends.
func (d *hostedDriver) await(ctx context.Context, generation uint64, enough func(chattransport.Facts) bool) chattransport.Facts {
	for {
		d.mu.Lock()
		facts, of := d.view.Facts()
		news, over := d.news, d.exited >= generation
		d.mu.Unlock()
		known := of == generation
		if !known {
			facts = chattransport.Facts{}
		}
		if over || known && !blankFacts(facts) && enough(facts) {
			return facts
		}
		select {
		case <-news:
		case <-d.closed:
			return facts
		case <-ctx.Done():
			return facts
		}
	}
}

// blankFacts reports that the process has said nothing yet that a choice needs.
func blankFacts(f chattransport.Facts) bool {
	return f.Model.List == nil && f.Level.List == nil && f.Mode.List == nil && f.Model.Current == "" && f.Mode.Current == ""
}

func currentChoice(f chattransport.Facts, option chattransport.Option) string {
	switch option {
	case chattransport.OptionModel:
		return f.Model.Current
	case chattransport.OptionLevel:
		return f.Level.Current
	}
	return f.Mode.Current
}

func choiceListed(f chattransport.Facts, option chattransport.Option) bool {
	switch option {
	case chattransport.OptionModel:
		return f.Model.List != nil
	case chattransport.OptionLevel:
		return f.Level.List != nil
	}
	return f.Mode.List != nil
}

// noteChoice tells the owner when the agent uses something else than what was
// chosen, and names both.
func (d *hostedDriver) noteChoice(option chattransport.Option, wanted, now string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	kind := "choice-" + string(option)
	if wanted == now {
		d.dropNoteLocked(kind)
		return
	}
	if now == "" {
		now = "one that " + d.rules.name() + " did not name"
	}
	d.noteLocked(kind, fmt.Sprintf("The chosen %s %s is not available in this conversation. It uses %s.", option, wanted, now), "", fmt.Sprintf("Choose another %s, or go on with this one", option))
}

func (r hostRules) name() string {
	if r.provider == "" {
		return "the agent"
	}
	return r.provider
}

// Configure makes a choice of the owner. It lasts for this conversation.
func (d *hostedDriver) Configure(ctx context.Context, c chattransport.Choice) error {
	d.choosing.Lock()
	defer d.choosing.Unlock()
	d.mu.Lock()
	facts, generation := d.view.Facts()
	d.mu.Unlock()
	if c.Option == chattransport.OptionMode && d.rules.forbids(c.Value) != "" {
		if err := facts.Offers(c); err != nil {
			return err // with the reason, when the agent has this mode
		}
		return chattransport.Refuse(fmt.Errorf("%w: mode %q", chattransport.ErrNotOffered, c.Value))
	}
	// The driver refuses what its provider does not offer.
	if err := chattransport.Configure(ctx, d.SessionDriver, c); err != nil {
		return err
	}
	d.catchUp(ctx)
	facts = d.present(generation)
	d.mu.Lock()
	d.wanted[c.Option] = c.Value
	if c.Option == chattransport.OptionMode && d.launchMode(c.Value) != nil {
		d.wanted[optionSandbox] = c.Value
	}
	if level := d.wanted[chattransport.OptionLevel]; c.Option == chattransport.OptionModel && level != "" && level != facts.Level.Current {
		// The agent picks the level of another model.
		delete(d.wanted, chattransport.OptionLevel)
		d.dropNoteLocked("choice-" + string(chattransport.OptionLevel))
	}
	d.mu.Unlock()
	d.noteChoice(c.Option, c.Value, currentChoice(facts, c.Option))
	return nil
}

// choices lists what the owner chose, for the journal.
func (d *hostedDriver) choices() []chattransport.Choice {
	d.mu.Lock()
	defer d.mu.Unlock()
	list := []chattransport.Choice{}
	for _, option := range []chattransport.Option{chattransport.OptionModel, chattransport.OptionLevel, chattransport.OptionMode, optionSandbox} {
		if value := d.wanted[option]; value != "" {
			list = append(list, chattransport.Choice{Option: option, Value: value})
		}
	}
	return list
}

func (d *hostedDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	d.mu.Lock()
	only, bound := d.only[turn.ID]
	unfit, lost := d.unfit, d.lost
	d.mu.Unlock()
	switch {
	case bound && how.Steer != only:
		return chattransport.Refuse(errTurnOver)
	case unfit:
		return chattransport.Refuse(errUnfitAgent)
	case lost != nil:
		return chattransport.Refuse(lost)
	}
	turn, how, err := d.withFiles(ctx, turn, how)
	if err != nil {
		return err
	}
	turn = d.withEarlier(turn, how)
	if how.Steer == "" {
		d.beginTurn(turn)
	}
	if err := d.SessionDriver.Send(ctx, turn, how); err != nil {
		if how.Steer == "" {
			d.dropTurn(turn.ID)
		}
		return err
	}
	return nil
}

// bind lets a message only join this turn. free lifts it again.
func (d *hostedDriver) bind(message string, turn chattransport.TurnID) (free func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.only[message] = turn
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.only, message)
	}
}

// hostedSession finds a conversation that this host runs, with its driver.
func (h *ExecutionHost) hostedSession(id string) (*HostSession, *hostedDriver, error) {
	session, err := h.Sessions().Session(id)
	if err != nil {
		return nil, nil, err
	}
	driver, ok := session.driver.(*hostedDriver)
	if !ok {
		return nil, nil, fmt.Errorf("%w: this conversation takes no such request", model.ErrUnavailable)
	}
	return session, driver, nil
}

func (s *HostSessions) savedChoices(ctx context.Context, id string) ([]chattransport.Choice, error) {
	journal, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var choices []chattransport.Choice
	err = eachHostRecord(ctx, journal, id, func(r hostlog.Record) error {
		if r.Kind != hostChoicesKind {
			return nil
		}
		choices = nil
		if err := json.Unmarshal(r.Payload, &choices); err != nil {
			return fmt.Errorf("%w: the choices of a conversation cannot be read", hostlog.ErrDamaged)
		}
		return nil
	})
	return choices, err
}

func (h *ExecutionHost) chooseInSession(ctx context.Context, c control.SessionCommand, choice chattransport.Choice) (control.SessionReply, error) {
	session, driver, err := h.hostedSession(c.Session)
	if err != nil {
		return control.SessionReply{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, hostChoiceWait)
	defer cancel()
	if session.running() == 0 {
		return control.SessionReply{}, fmt.Errorf("%w: the agent is not running; the next message starts it again", model.ErrUnavailable)
	}
	if err := driver.Configure(ctx, choice); err != nil {
		switch {
		case errors.Is(err, chattransport.ErrNotOffered):
			err = fmt.Errorf("%w: %w", model.ErrInvalid, err)
		case errors.Is(err, chattransport.ErrTurnBusy):
			err = fmt.Errorf("%w: %w", model.ErrConflict, err)
		}
		return control.SessionReply{}, hostSessionError(session.outbox.maskError(err))
	}
	session.publish()
	payload, err := json.Marshal(driver.choices())
	if err != nil {
		return control.SessionReply{}, err
	}
	save, done := saveContext(ctx)
	defer done()
	if _, err := session.journal.Append(save, session.id, hostlog.Entry{Kind: hostChoicesKind, Payload: payload}); err != nil {
		return control.SessionReply{}, hostSessionError(fmt.Errorf("the agent uses it now, but it could not be saved for later: %w", err))
	}
	return control.SessionReply{Facts: h.sessionFacts(session, driver)}, nil
}

// runProviderCommand sends a command of the provider as a message of the owner.
// The ID of the request is the message's, so it is never sent twice.
func runProviderCommand(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.RunProviderCommand) (control.SessionReply, error) {
	session, driver, err := h.hostedSession(c.Session)
	if err != nil {
		return control.SessionReply{}, err
	}
	if h.Sessions().draining() {
		return control.SessionReply{}, fmt.Errorf("%w: this Marshal host is ending", model.ErrUnavailable)
	}
	old, err := session.journal.Queued(ctx, session.id, c.RequestID)
	if err == nil {
		return control.SessionReply{Message: hostedMessage(old)}, nil
	}
	if !errors.Is(err, hostlog.ErrNoMessage) {
		return control.SessionReply{}, hostSessionError(err)
	}
	facts := driver.now()
	commands := facts.Commands
	if slices.Contains(facts.ScreenOnly, string(op.Command)) {
		return control.SessionReply{}, fmt.Errorf("%w: /%s works only in %s's own terminal", model.ErrUnavailable, op.Command, driver.rules.name())
	}
	if commands == nil {
		return control.SessionReply{}, fmt.Errorf("%w: the agent has not said yet which commands it has", model.ErrUnavailable)
	}
	if !slices.ContainsFunc(commands, func(p chattransport.ProviderCommand) bool { return p.Name == string(op.Command) }) {
		return control.SessionReply{}, fmt.Errorf("%w: the agent has no command /%s", model.ErrInvalid, op.Command)
	}
	text := strings.TrimSpace("/" + string(op.Command) + " " + op.Arguments)
	saved, err := session.Send(ctx, HostMessage{ID: c.RequestID, Text: text})
	if err != nil {
		return control.SessionReply{}, hostSessionError(err)
	}
	return control.SessionReply{Message: hostedMessage(saved)}, nil
}

// turnShown finds the running turn by its own ID or by the one in the transcript.
func (c *HostSession) turnShown(id control.Ref) (chattransport.TurnID, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn.ID == "" || string(id) != c.turn.ID && string(id) != c.shownAs {
		return "", false
	}
	return chattransport.TurnID(c.turn.ID), true
}

// onlyTurn interrupts one turn and no other.
type onlyTurn struct {
	chattransport.SessionDriver
	turn    chattransport.TurnID
	another *bool
}

func (o onlyTurn) Interrupt(ctx context.Context, turn chattransport.TurnID) error {
	if turn != o.turn {
		*o.another = true
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	return o.SessionDriver.Interrupt(ctx, turn)
}

func stopSessionTurn(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.StopTurn) (control.SessionReply, error) {
	session, err := h.Sessions().Session(c.Session)
	if err != nil {
		return control.SessionReply{}, err
	}
	turn, ok := session.turnShown(op.Turn)
	if !ok {
		return control.SessionReply{}, fmt.Errorf("%w: this turn is not running", model.ErrConflict)
	}
	if !session.driver.Capabilities().Interrupt {
		return control.SessionReply{}, fmt.Errorf("%w: this agent cannot be stopped in the middle of a turn", model.ErrUnavailable)
	}
	var another bool
	forget := session.stopping(string(turn))
	err = session.queue.Stop(ctx, onlyTurn{session.driver, turn, &another})
	if err != nil || another {
		forget()
	}
	defer session.publish()
	switch {
	case err != nil:
		return control.SessionReply{}, hostSessionError(err)
	case another:
		return control.SessionReply{}, fmt.Errorf("%w: this turn had just ended and the next one runs; the messages that wait are held", model.ErrConflict)
	}
	session.withdraw(func(o chattransport.Observation) bool { return o.Turn == turn })
	return control.SessionReply{}, nil
}

// onlyInto delivers a message into one running turn or not at all.
type onlyInto struct {
	chattransport.SessionDriver
	turn chattransport.TurnID
}

func (o onlyInto) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	if how.Steer != o.turn {
		return chattransport.Refuse(errTurnOver)
	}
	return o.SessionDriver.Send(ctx, turn, how)
}

// addToSessionTurn adds a message to the running turn. It goes through the
// queue, which knows whether the agent got it, but it never waits there and
// never becomes a turn of its own.
func addToSessionTurn(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.AddToTurn) (control.SessionReply, error) {
	session, driver, err := h.hostedSession(c.Session)
	if err != nil {
		return control.SessionReply{}, err
	}
	old, err := session.journal.Queued(ctx, session.id, string(op.Message))
	switch {
	case err == nil && old.State == hostlog.MessageWithdrawn:
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrConflict, errTurnOver)
	case err == nil && old.State != hostlog.MessageIntent && old.State != hostlog.MessageRefused:
		return control.SessionReply{Message: hostedMessage(old)}, nil // it was added before
	case err == nil:
		return control.SessionReply{}, fmt.Errorf("%w: this message already waits", model.ErrConflict)
	case !errors.Is(err, hostlog.ErrNoMessage):
		return control.SessionReply{}, hostSessionError(err)
	}
	defer session.beginSending()()
	if h.Sessions().draining() {
		return control.SessionReply{}, fmt.Errorf("%w: this Marshal host is ending", model.ErrUnavailable)
	}
	if !driver.Capabilities().Steer {
		return control.SessionReply{}, fmt.Errorf("%w: this agent takes nothing into a running turn; send it as the next message", model.ErrUnavailable)
	}
	turn, ok := session.turnShown(op.Turn)
	if !ok {
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrConflict, errTurnOver)
	}
	message := string(op.Message)
	defer driver.bind(message, turn)()
	// While this is held, the queue starts no turn with the message.
	session.resuming.Lock()
	defer session.resuming.Unlock()
	defer session.Wake()
	defer session.publish()
	saved, err := session.queue.Add(ctx, OutboxMessage{ID: message, Text: string(op.Text)})
	if err != nil {
		return control.SessionReply{}, hostSessionError(err)
	}
	generation := session.running()
	sent, failed := session.queue.SendNow(ctx, onlyInto{hostSender{driver, session, generation}, turn}, generation, message, saved.Revision)
	save, done := saveContext(ctx)
	defer done()
	now, err := session.journal.Queued(save, session.id, message)
	if err != nil {
		return control.SessionReply{}, hostSessionError(errors.Join(failed, err))
	}
	if now.State != hostlog.MessageIntent && now.State != hostlog.MessageRefused {
		// Also one whose arrival is not known: its state says so.
		return control.SessionReply{Message: hostedMessage(now)}, nil
	}
	if _, err := session.queue.Remove(save, message, now.Revision); err != nil {
		return control.SessionReply{}, hostSessionError(errors.Join(failed, err))
	}
	if _, runs := session.turnShown(op.Turn); failed == nil || !runs || sent.Turn == "" {
		failed = errTurnOver
	}
	return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrConflict, failed)
}

func putSessionPicture(_ context.Context, h *ExecutionHost, c control.SessionCommand, op control.PutAttachment) (control.SessionReply, error) {
	session, err := h.Sessions().Session(c.Session)
	if err != nil {
		return control.SessionReply{}, err
	}
	if !session.driver.Capabilities().Pictures {
		return control.SessionReply{}, fmt.Errorf("%w: this agent takes no pictures", model.ErrUnavailable)
	}
	picture, err := h.Sessions().Pictures().Put(session.id, op.Data)
	switch {
	case errors.Is(err, ErrPictureType), errors.Is(err, ErrPictureSize):
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrInvalid, err)
	case errors.Is(err, ErrPictureRoom):
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrConflict, err)
	case err != nil:
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrUnavailable, err)
	}
	return control.SessionReply{Attachment: &control.Attachment{ID: control.Ref(picture.ID), FileName: control.Text(op.FileName), MediaType: picture.Type, Size: int64(len(op.Data))}}, nil
}

func hostedMessage(m hostlog.QueuedMessage) *control.QueuedMessage {
	return &control.QueuedMessage{ID: control.Ref(m.ID), Revision: m.Revision, State: string(m.State), Held: m.Held, FromMarshal: m.Notice,
		Turn: shownRef(m.Turn), Repeats: shownRef(m.Repeats), RepeatedBy: shownRef(m.RepeatedBy), Text: control.Text(m.Text)}
}
