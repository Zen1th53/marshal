package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver/acpworker"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
)

// roleTurnTries is how often a call may answer until its answer has the right
// form.
const roleTurnTries = 3

// roleTurnRunner starts the adapter of a call; nil is a process of its own.
var roleTurnRunner chattransport.Runner

// roleTurn is one call of the planner, a reviewer, the final checker or an
// architecture role over the ACP adapter.
type roleTurn struct {
	provider, binary, dir string
	env                   []string
	model                 string
	session               string // the provider's own, to go on with
	prompt, schema        string
	// servers are the launch options with Marshal's own tool server.
	servers []string
	folders []string // more folders to read
	pages   string   // the folder with the pages of a hand-in
	check   func(payload json.RawMessage) error
	tell    func(line string)
}

// roleTurnOverACP says whether the calls of a provider use its adapter here.
func roleTurnOverACP(provider string) bool {
	adapters := acpAdapters.Load()
	return (provider == "claude" || provider == "codex") && hostEdition() != hostEditionGoverned &&
		adapters != nil && *adapters != nil && (*adapters).Wanted(provider)
}

// ask makes the call. record is what the provider's command line would have
// printed, so that whoever reads limits, models or faults in it reads the same.
// The error is a *ACPAdapterProblem when there is no adapter to ask.
func (t roleTurn) ask(ctx context.Context) (record []byte, payload json.RawMessage, err error) {
	about, question, err := t.question()
	if err != nil {
		return nil, nil, err
	}
	question.Check = func(answer string) error {
		found, err := answerIn(answer, t.schema)
		if err == nil && t.check != nil {
			err = t.check(found)
		}
		if err == nil {
			payload = found
		}
		return err
	}
	record, _, err = t.send(ctx, about, question)
	return record, payload, err
}

// send asks a question over the adapter, and once more over another version when
// a new one does not open the session.
func (t roleTurn) send(ctx context.Context, about acpworker.Adapter, question acpworker.Question) (record []byte, answer string, err error) {
	var after *ACPAdapter
	for again := false; ; again = true {
		a, err := (*acpAdapters.Load()).Adapter(ctx, t.provider, ACPAdapterWish{CLI: t.binary, After: after, Progress: t.progress()})
		if err == nil && a == nil {
			err = errors.New("no ACP adapter was found")
		}
		if err != nil {
			return nil, "", err
		}
		for _, line := range a.Notices {
			t.say(line)
		}
		launch := about
		launch.Version, launch.Command, launch.Env = a.Version, append([]string{a.Binary}, a.Command...), slices.Concat(about.Env, a.Env)
		question.Opened = a.Opened
		record, answer, err = launch.Ask(ctx, question)
		var closed *acpworker.NotOpenedError
		if errors.As(err, &closed) && !closed.NotAdapter && ctx.Err() == nil {
			stepped := ""
			if a.Failed != nil {
				stepped = a.Failed(err)
			}
			if stepped != "" && !again {
				a.close()
				t.say(stepped)
				after = a
				continue
			}
			if a.Explain != nil {
				if line := a.Explain(err); line != "" {
					err = &ACPAdapterProblem{Line: line}
				}
			}
		}
		var wrong *acpworker.WrongFormError
		switch {
		case err == nil || errors.As(err, &wrong):
			if a.TurnDone != nil {
				a.TurnDone()
			}
		case acpworker.AdapterEndedDuring(err) && ctx.Err() == nil && a.TurnCrashed != nil:
			t.say(a.TurnCrashed())
		}
		a.close()
		if errors.Is(err, acp.ErrSignIn) {
			err = fmt.Errorf("%s is not signed in: %w", ProviderDisplayName(t.provider), err)
		}
		return record, answer, err
	}
}

func (t roleTurn) say(line string) {
	if t.tell != nil && line != "" {
		t.tell(line)
	}
}

func (t roleTurn) progress() func(string) {
	last := ""
	return func(title string) {
		if title != last {
			last = title
			t.say(title)
		}
	}
}

func (t roleTurn) question() (acpworker.Adapter, acpworker.Question, error) {
	q := acpworker.Question{Dir: t.dir, Env: t.env, Session: t.session, Prompt: answerPrompt(t.prompt, t.schema), Tries: roleTurnTries, Runner: roleTurnRunner}
	if t.provider == "codex" {
		about, err := t.codex()
		return about, q, err
	}
	var err error
	q.Claude, err = t.claude()
	return acpworker.Adapter{Marshal: buildversion.Version, Env: []string{"CLAUDE_CODE_EXECUTABLE=" + t.binary}, Without: []string{"CLAUDE_CODE_EXECUTABLE"}}, q, err
}

// claudeReads are the built-in tools of a call to Claude Code. None of them can
// change anything.
var claudeReads = []string{"Read", "Glob", "Grep"}

func (t roleTurn) claude() (acp.ClaudeOptions, error) {
	o := acp.ClaudeOptions{Model: t.model, Folders: slices.Clone(t.folders),
		Deny: slices.Concat(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules())}
	rest, err := claudeMarshalArgsOverACP(&o, t.servers)
	if err == nil {
		err = claudeArgsOverACP(&o, rest)
	}
	if err != nil {
		return o, err
	}
	o.Restricted, o.OnlyMCPServers, o.Tools = true, true, slices.Clone(claudeReads)
	if len(o.Servers) > 0 {
		for _, tool := range sessionmcp.KnowledgeTools() {
			o.Allowed = append(o.Allowed, acp.ClaudeToolName("marshal", tool))
		}
	}
	if t.pages != "" {
		o.Folders = append(o.Folders, t.pages)
		o.Allowed = append(o.Allowed, claudePagesRule(t.pages))
	}
	if o.Model == "" {
		// Claude Code's own default can be Fable, which only the owner names.
		o.Model = roleDefaultModel("reviewer", "claude", providers.Catalog{})
	}
	return o, nil
}

// codex is the call in the read-only sandbox. As at a worker, Codex asks for
// what goes past it, and Marshal refuses.
func (t roleTurn) codex() (acpworker.Adapter, error) {
	config, err := codexSettings(t.servers)
	if err != nil {
		return acpworker.Adapter{}, err
	}
	config["sandbox_mode"], config["approval_policy"], config["approvals_reviewer"] = acp.CodexReadOnly, "on-request", "user"
	if err := codexNamesTrust(HostLaunch{Role: HostRoleMarshal, Provider: "codex", root: t.dir, dir: t.dir, Env: t.env}, config); err != nil {
		return acpworker.Adapter{}, err
	}
	settings, err := json.Marshal(config)
	if err != nil {
		return acpworker.Adapter{}, notCarried("a number among the Codex settings")
	}
	return acpworker.Adapter{Marshal: buildversion.Version, Codex: &acpworker.Codex{Mode: acp.CodexReadOnly, Model: t.model},
		Without: slices.Clone(codexAdapterVars), Env: []string{"CODEX_CONFIG=" + string(settings), "INITIAL_AGENT_MODE=" + acp.CodexReadOnly}}, nil
}

// overACP makes the call of a turn over the adapter. cmd is the launch of the
// direct call, whose program, folder and environment hold here too.
func (m *MarshalCLI) overACP(ctx context.Context, cmd *exec.Cmd, t roleTurn) ([]byte, json.RawMessage, error) {
	if cmd.Err != nil {
		return nil, nil, cmd.Err
	}
	t.provider, t.binary, t.dir, t.env = m.Provider, cmd.Path, cmd.Dir, cmd.Env
	t.session = m.ConversationID
	if m.service != nil && m.service.RecordActivity != nil {
		t.tell = m.service.RecordActivity
	}
	for i, folder := range t.folders {
		t.folders[i] = strings.TrimPrefix(folder, "--add-dir=")
	}
	return t.ask(ctx)
}
