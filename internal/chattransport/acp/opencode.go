package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	openCodeSignIn = "opencode auth login"

	// openCodeChildren is OpenCode's name for its sub-agents, once as what a
	// client can read and once as the mark on what they do.
	openCodeChildren = "opencode/child-session-updates"
	openCodeChild    = "opencode/child-session"

	// openCodeCompaction marks an update that says how a compaction goes.
	openCodeCompaction = "opencode/compaction"

	// openCodeRefused replaces the bare "cancelled" with which OpenCode ends
	// the turn when a request is refused.
	openCodeRefused = "You refused; the turn ended."
)

// OpenCodeOptions is what a host decides for a conversation with OpenCode.
//
// OpenCode takes no instructions over the protocol. A host puts Marshal's into
// the configuration of the process (Session.Env), together with the rules for
// commands that need root.
type OpenCodeOptions struct {
	// Version is Marshal's version, which OpenCode is told.
	Version string
	// MCPServers are the servers OpenCode connects to in every session.
	MCPServers []MCPServer
	// Folders are more folders the agent may work in.
	Folders []string
	// Choices are set in every new process; see Options.Choices and
	// OpenCodeChoices.
	Choices []chattransport.Choice
}

// NewOpenCode returns an unstarted session driver for a conversation of the
// owner with OpenCode. It is also a chattransport.Configurer and a
// chattransport.Answerer. Its modes are OpenCode's agents.
//
// The driver puts every request on Events and answers none. What the owner's
// OpenCode configuration allows is not asked.
func NewOpenCode(o OpenCodeOptions, d chattransport.DriverOptions) chattransport.SessionDriver {
	return New(Options{
		Name: "OpenCode", Command: []string{"acp"}, Version: o.Version,
		MCPServers:  o.MCPServers,
		Folders:     o.Folders,
		KnownResume: true,
		Copies:      true,
		Choices:     o.Choices,
		Refused:     openCodeRefused,
		SignIn:      openCodeSignIn,
		Questions:   true,
		OwnAnswer:   "_custom",
		Steer:       &Steering{Method: "_session/steering", Offered: openCodeSteers, Taken: openCodeTook},
		Helpers:     OpenCodeHelpers(),
		Compaction:  openCodeCompaction,
	}, d)
}

// OpenCodeHelpers reads OpenCode's sub-agents. Their call returns at once and
// they work on after the turn, so OpenCode is asked to report them for as long
// as they run.
func OpenCodeHelpers() *Helpers {
	return &Helpers{
		Capability: openCodeChildren, Method: "opencode/session/child_update",
		Mark: openCodeChild, Made: openCodeMade,
	}
}

func openCodeSteers(meta json.RawMessage) bool {
	var in struct {
		Steering struct {
			Supported bool `json:"supported"`
		} `json:"steering"`
	}
	return json.Unmarshal(meta, &in) == nil && in.Steering.Supported
}

func openCodeTook(reply json.RawMessage) error {
	var in struct {
		Outcome string `json:"outcome"`
	}
	switch _ = json.Unmarshal(reply, &in); in.Outcome {
	case "injected":
		return nil
	case "promptRequired":
		return chattransport.Refuse(fmt.Errorf("%w: OpenCode has no running turn", chattransport.ErrNotRunning))
	}
	return errors.New("OpenCode did not say whether it took the message")
}

// openCodeMade reads the session of a sub-agent. OpenCode names it in the
// result of the call that started it, and in the input of one that goes on
// with it.
func openCodeMade(tool string, input, output json.RawMessage) string {
	if tool != "subagent" && tool != "task" { // the second is its older name
		return ""
	}
	var result struct {
		Metadata struct {
			SessionID string `json:"sessionID"`
		} `json:"metadata"`
	}
	if json.Unmarshal(output, &result) == nil && result.Metadata.SessionID != "" {
		return result.Metadata.SessionID
	}
	var asked struct {
		SessionID string `json:"sessionID"`
	}
	_ = json.Unmarshal(input, &asked)
	return asked.SessionID
}

// OpenCodeChoices are the choices that mean a model as OpenCode names it:
// "provider/model" or "provider/model#variant". `opencode acp` has no launch
// option for it, and a configured default would lose to a model that the
// owner's agent names.
func OpenCodeChoices(model string) []chattransport.Choice {
	model, variant, _ := strings.Cut(strings.TrimSpace(model), "#")
	if model == "" {
		return nil
	}
	out := []chattransport.Choice{{Option: chattransport.OptionModel, Value: model}}
	if variant != "" {
		out = append(out, chattransport.Choice{Option: chattransport.OptionLevel, Value: variant})
	}
	return out
}

// OpenCodeNotReported says in one line what OpenCode does not offer and what
// these facts of a session lack because OpenCode does not report it.
func OpenCodeNotReported(f chattransport.Facts) string {
	missing := []string{"the limits of the account"}
	if f.Account == "" && f.Plan == "" {
		missing = append(missing, "the account and its plan")
	}
	if f.Servers == nil {
		missing = append(missing, "the state of its tool servers")
	}
	if f.Steps == nil {
		missing = append(missing, "a to-do list")
	}
	return "OpenCode does not report " + strings.Join(missing, ", ") + ". It does not offer going back to an earlier message."
}
