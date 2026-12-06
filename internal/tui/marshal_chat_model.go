package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/antigravity"
	"github.com/Zen1th53/marshal/internal/project"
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

// marshalTurnModel is the model the Marshal's own turns (review, planning,
// task drafts, architecture) run on provider: the model its chat runs, so a
// Marshal that chats on the chosen model never reviews on another one.
func (w *Workspace) marshalTurnModel(ctx context.Context, provider string) string {
	if chosen := w.ownerMarshalModel(ctx, provider); chosen != "" {
		return chosen
	}
	switch providerWorker(provider) {
	case "agy":
		return agyMarshalModel(ctx)
	case "opencode":
		return w.openCodeModel(ctx)
	}
	return ""
}

// ownerMarshalModel is the model the owner chose for provider with /model
// select (or /claude model, /codex model): the Marshal chat and the
// Marshal's own turns on provider run it. "" when the owner chose none, and
// the provider's own default (agy: the Marshal's Gemini 4 Neon) applies. An
// agy selector other than auto is resolved against what agy offers now.
func (w *Workspace) ownerMarshalModel(ctx context.Context, provider string) string {
	if w == nil || w.runtime == nil {
		if providerWorker(provider) == "opencode" {
			return w.openCodeModel(ctx)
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
	case "agy":
		pref, err := w.runtime.AgyModelPreference(ctx)
		selector := strings.TrimSpace(pref.Model)
		if err != nil || selector == "" || strings.EqualFold(selector, antigravity.SelectAuto) {
			return ""
		}
		if !antigravity.IsSelector(selector) {
			return selector
		}
		models, err := agyListModels(ctx)
		if err != nil {
			return ""
		}
		id, err := antigravity.Resolve(selector, models)
		if err != nil {
			return ""
		}
		return id
	case "opencode":
		return w.openCodeModel(ctx)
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
func openCodeLaunchEnv(env []string, modelName string) ([]string, error) {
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
	switch perm := config["permission"].(type) {
	case nil:
		config["permission"] = map[string]any{"task": "deny"}
	case map[string]any:
		if _, set := perm["task"]; !set {
			perm["task"] = "deny"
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

// openCodeSessionEnv is openCodeLaunchEnv for a launch from this workspace:
// the model comes from openCodeModel unless the launch named one (named).
func (w *Workspace) openCodeSessionEnv(ctx context.Context, env []string, named bool) ([]string, error) {
	modelName := ""
	if !named {
		modelName = w.openCodeModel(ctx)
	}
	return openCodeLaunchEnv(env, modelName)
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
