package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/antigravity"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/worker"
)

// The model a Marshal chat runs, for the providers whose model Marshal names.
//
// Antigravity's limits are per model family ("Gemini", "Claude and GPT"), so
// agy can lead while one family is spent. The Marshal on agy runs Gemini 4
// Neon at high effort (medium when high is not offered): the pickers, the
// readiness check and the chat launch all judge and run that family, so a
// provider the picker offers is the provider that starts.
//
// OpenCode reports no current model. Its chat runs the owner's choice
// (/model select opencode), else MARSHAL_OPENCODE_MODEL, else the model its
// last check ran, set through OPENCODE_CONFIG_CONTENT: the OpenCode TUI has
// no --model flag (given one, it prints its help and exits).

// agyMarshalSelector is resolved against `agy models` at launch.
const agyMarshalSelector = "neon-high"

// marshalChatModelID is the model whose limits decide whether provider can
// lead: Antigravity's Marshal family, named before the exact model is known
// (usage.MarshalFamilyModel, the one rule the picker, the Board and startup
// readiness share); "" for a provider whose limits are not per family.
func marshalChatModelID(provider string) string {
	return usage.MarshalFamilyModel(providerWorker(provider))
}

// agyListModels lists what the signed-in agy offers; tests replace it.
var agyListModels = func(ctx context.Context) ([]antigravity.Model, error) {
	binary, err := project.FindBinary(antigravityBinary)
	if err != nil {
		return nil, err
	}
	return antigravity.DiscoverModels(ctx, binary, worker.New(30*time.Second, 2*time.Second, 1<<20))
}

// agyMarshalModel is the exact model the agy Marshal chat runs: Gemini 4 Neon
// at high effort, the nearest effort when high is not offered; "" when agy
// cannot list its models or offers no Neon model (agy's own choice applies).
func agyMarshalModel(ctx context.Context) string {
	models, err := agyListModels(ctx)
	if err != nil {
		return ""
	}
	id, err := antigravity.Resolve(agyMarshalSelector, models)
	if err != nil || !strings.HasPrefix(id, "gemini-") {
		return ""
	}
	return id
}

// argsNameModel reports whether args already choose a model.
func argsNameModel(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-m" || a == "--model" || strings.HasPrefix(a, "--model=") {
			return true
		}
	}
	return false
}

// withAgyMarshalModel adds --model <Neon> to an agy Marshal chat launch that
// names no model itself. defaulted is set when no Neon model resolved, so
// the chat runs agy's own default model.
func withAgyMarshalModel(ctx context.Context, root string, args []string) (out []string, defaulted bool) {
	if argsNameModel(args) {
		return args, false
	}
	id := agyMarshalModel(ctx)
	if id == "" {
		return args, true
	}
	return insertBeforeKickoff("antigravity", root, args, []string{"--model", id}), false
}

// agyDefaultModelNote is the Activity line for an agy Marshal chat that runs
// agy's own default model: the pickers and readiness judged agy on the
// Gemini family, which may not be the family it runs.
const agyDefaultModelNote = "The agy Marshal runs agy's own default model: agy listed no Gemini 4 Neon model (or could not list its models). The limits Marshal showed for agy are the Gemini family's and may not apply to that model."

// agyDefaultModelSpent is why an agy Marshal chat that would run agy's own
// default model does not start: the current reading has every family spent,
// so that model's family is spent too.
const agyDefaultModelSpent = "agy listed no Gemini 4 Neon model, so the chat would run agy's own default model, and every agy model family is at its limit now. Wait for agy's limit to reset or choose another Marshal (m)"

// agyEveryFamilySpentRefusal is why an agy Marshal chat does not start
// while the current reading has every agy model family spent.
const agyEveryFamilySpentRefusal = "The agy Marshal chat did not start because every agy model family is at its limit now. Wait for agy's limit to reset or choose another Marshal."

// agyEveryFamilySpent reports whether q, a current agy reading, leaves no
// family any room: agy offers no family, or every window it reports is used
// up. A stale or unknown reading never says so.
func agyEveryFamilySpent(q usage.Quota, now time.Time) bool {
	if q.Stale {
		return false
	}
	if q.OfferedNone() {
		return true
	}
	if !q.Known {
		return false
	}
	seen := false
	for _, win := range q.Windows {
		if !win.Known() || !win.ResetsAt.After(now) {
			continue
		}
		seen = true
		if win.UsedShown() < 100 {
			return false
		}
	}
	return seen
}

// marshalTurnModel supplies the chat's model preference for the Marshal's own
// turns. A Codex review can use another model offered by the active account.
func (w *Workspace) marshalTurnModel(ctx context.Context, provider string) string {
	if chosen := w.ownerMarshalModel(ctx, provider); chosen != "" {
		return chosen
	}
	switch providerWorker(provider) {
	case "agy":
		return agyMarshalModel(ctx)
	case "opencode":
		return w.runtime.ExplicitOpenCodeModel(ctx)
	}
	return ""
}

// ownerMarshalModel is the model the owner chose for provider with /model
// select (or /claude model, /codex model): the Marshal chat and the
// Marshal's own turns on provider run it. An empty result leaves model
// selection to the role picker. The agy model is selected automatically.
func (w *Workspace) ownerMarshalModel(ctx context.Context, provider string) string {
	// The Marshal's own model (marshal-model) comes first: it is the
	// owner's choice for the planner, not for the workers.
	if chosen, _, err := w.marshalOwnChoice(ctx, provider); err == nil && chosen != "" {
		switch providerWorker(provider) {
		case "claude", "codex":
			return chosen
		}
	}
	return w.preferredMarshalModel(ctx, provider)
}

// preferredMarshalModel is the model chosen for provider with /model select,
// which the Marshal runs when the owner chose no Marshal model of its own.
func (w *Workspace) preferredMarshalModel(ctx context.Context, provider string) string {
	if w == nil || w.runtime == nil {
		if providerWorker(provider) == "opencode" {
			return strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_MODEL"))
		}
		return ""
	}
	switch providerWorker(provider) {
	case "claude":
		if pref, err := w.runtime.ClaudeModelPreference(ctx); err == nil {
			return strings.TrimSpace(pref.Model)
		}
	case "codex":
		if pref, err := w.runtime.CodexModelPreference(ctx); err == nil {
			return strings.TrimSpace(pref.Model)
		}
	case "opencode":
		return w.runtime.ExplicitOpenCodeModel(ctx)
	}
	return ""
}

// openCodeModel is the model an OpenCode launch from this workspace runs.
func (w *Workspace) openCodeModel(ctx context.Context) string {
	if w.runtime != nil {
		return w.runtime.OpenCodeModel(ctx)
	}
	// No project store attached: the model named for this launch.
	return strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_MODEL"))
}

// openCodeLaunchEnv sets, in the launch's OPENCODE_CONFIG_CONTENT, the model
// the OpenCode session runs (when Marshal knows one and the owner named none
// in the launch) and denies OpenCode's own subagents ("task"): in a Marshal
// chat or an OpenCode session opened from the Board, tasks, builds, reviews
// and merges go through Marshal's tools, never through subagents in
// worktrees of OpenCode's own that merge onto main unreviewed. A permission
// the person set for task in their own OPENCODE_CONFIG_CONTENT is kept.
//
// For the Marshal chat (marshalChat) it also denies MARSHAL's private state
// (openCodeMarshalStateDeny), in every mode.
func openCodeLaunchEnv(env []string, modelName string, marshalChat bool) ([]string, error) {
	existing, at := "", -1
	for i, e := range env {
		if v, ok := strings.CutPrefix(e, "OPENCODE_CONFIG_CONTENT="); ok {
			existing, at = v, i
		}
	}
	config := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &config); err != nil || config == nil {
			return env, fmt.Errorf("OPENCODE_CONFIG_CONTENT is not a JSON object")
		}
	}
	if m := strings.TrimSpace(modelName); m != "" {
		if _, set := config["model"]; !set {
			config["model"] = m
		}
	}
	if config["permission"] == nil {
		config["permission"] = map[string]any{}
	}
	if perm, ok := config["permission"].(map[string]any); ok {
		if _, set := perm["task"]; !set {
			perm["task"] = "deny"
		}
		if marshalChat {
			openCodeMarshalStateDeny(perm)
		}
	}
	data, err := json.Marshal(config)
	if err != nil {
		return env, err
	}
	entry := "OPENCODE_CONFIG_CONTENT=" + string(data)
	out := append([]string(nil), env...)
	if at >= 0 {
		out[at] = entry
		return out, nil
	}
	return append(out, entry), nil
}

// openCodeMarshalDenyCommands are the commands the OpenCode Marshal chat may
// never run, as the Claude and agy chats may not: sqlite3 reads MARSHAL's
// state database behind its tools, and tmux reads or types into the owner's
// Board pane.
var openCodeMarshalDenyCommands = []string{"sqlite3 *", "tmux *"}

// openCodeMarshalStateDeny adds to an OpenCode permission block the rules
// that keep the Marshal chat off MARSHAL's private state: its file tools
// (read, edit) and its shell (bash) are denied every path in
// marshalPrivateStatePaths, and the shell sqlite3 and tmux. Nothing else is
// denied or asked: the project, Git and every other command stay under the
// provider's own permission modes, in Manual as in Auto.
//
// The schema was checked against OpenCode 2.4.1 (`opencode debug agents
// --standalone` with this block): bash, read and edit each take an action
// or an object of pattern to action, a pattern's * matches any run of
// characters, and a later rule wins over an earlier one. A rule is added
// only where the person's own block has none for that pattern; an action
// they set for the whole tool ("edit": "ask") stays as its "*" rule, which
// sorts before every pattern added here.
func openCodeMarshalStateDeny(perm map[string]any) {
	var paths []string
	for _, rel := range marshalPrivateStatePaths() {
		// The leading * takes the path in any form: absolute, relative,
		// or inside a longer shell command; the trailing one takes the
		// database's journal files and everything below a folder.
		if strings.HasPrefix(rel, "state.db-") {
			continue
		}
		paths = append(paths, "*"+statepath.DirName+"/"+rel+"*")
	}
	deny := func(tool string, patterns []string) {
		var rules map[string]any
		switch v := perm[tool].(type) {
		case nil:
			rules = map[string]any{}
		case string:
			rules = map[string]any{"*": v}
		case map[string]any:
			rules = v
		default:
			return
		}
		for _, pattern := range patterns {
			if _, set := rules[pattern]; !set {
				rules[pattern] = "deny"
			}
		}
		perm[tool] = rules
	}
	deny("read", paths)
	deny("edit", paths)
	deny("bash", append(append([]string(nil), openCodeMarshalDenyCommands...), paths...))
}

// openCodeSessionEnv is openCodeLaunchEnv for a launch from this workspace:
// the model comes from openCodeModel unless the launch named one (named).
func (w *Workspace) openCodeSessionEnv(ctx context.Context, env []string, named, marshalChat bool) ([]string, error) {
	modelName := ""
	if !named {
		modelName = w.openCodeModel(ctx)
	}
	if marshalChat && !named {
		explicit := w.runtime.ExplicitOpenCodeModel(ctx)
		for _, entry := range env {
			if raw, ok := strings.CutPrefix(entry, "OPENCODE_CONFIG_CONTENT="); ok {
				var config struct{ Model string }
				if err := json.Unmarshal([]byte(raw), &config); err != nil {
					return nil, fmt.Errorf("OPENCODE_CONFIG_CONTENT is not a JSON object")
				}
				explicit = firstSet(config.Model, explicit)
			}
		}
		var err error
		modelName, err = w.runtime.SelectMarshalRoleModel(ctx, "planner", "opencode", explicit, modelName)
		if err != nil {
			w.RecordActivity(err.Error())
			return nil, err
		}
		w.recordRoleModelWarning("planner", "opencode", explicit)
	}
	return openCodeLaunchEnv(env, modelName, marshalChat)
}

func (w *Workspace) recordRoleModelWarning(role, provider, id string) {
	if warning := app.RoleModelWarning(role, provider, id); warning != "" {
		w.RecordActivity(warning)
	}
}

func nativeModelArg(args []string) string {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if (arg == "--model" || arg == "-m") && i+1 < len(args) {
			return args[i+1]
		}
		if id, ok := strings.CutPrefix(arg, "--model="); ok {
			return id
		}
	}
	return ""
}

// plainSessionBriefingNote tells an OpenCode session opened from the Board
// (not the Marshal chat) what it is: plain OpenCode with Marshal's memory
// tools, without Marshal's task tools. Marshal's functions (architecture,
// tasks, build, review, merge, check, close) run in the Marshal chat, so a
// "tasks" order here is never split into OpenCode's own subagents and
// worktrees and merged onto main unreviewed.
func plainSessionBriefingNote(provider string) string {
	if canonicalNeutralProvider(provider) != "opencode" {
		return ""
	}
	return `
### This session is plain OpenCode

This session was opened from MARSHAL's Board, but it is not the Marshal and has
no MARSHAL task tools. When the owner asks for a MARSHAL function (architecture,
tasks, build, review, merge, check or close), tell them it runs in the Marshal
chat (Enter on the Board) and do not do it here. Never split work into your own
subagents or worktrees, and never merge or push to the main branch yourself.
Ordinary changes the owner asks for here you make yourself, in this checkout.
`
}
