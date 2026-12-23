package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	claudeName   = "Claude Code"
	claudeSignIn = "claude auth login"

	// claudeAsks is the mode in which Claude Code asks for what its own rules do
	// not decide. The adapter would start in one where a model decides.
	claudeAsks = "default"

	claudeFiveHours = "5h"
	claudeWeek      = "wk"
)

// ClaudeOptions is what a host decides for a conversation with Claude Code over
// its adapter.
type ClaudeOptions struct {
	// Version is Marshal's version, which the adapter is told.
	Version string
	// Model is always named: without one Claude Code takes a default of its own,
	// which can be a model that only the owner may choose.
	Model string
	// Level is the thinking level, or empty for the model's own.
	Level string
	// Mode is the permission mode of each new process, or empty for the one that
	// asks. The agent has to confirm it.
	Mode string
	// Instructions are added to Claude Code's own.
	Instructions string
	// MCPServers are the only servers of the session.
	MCPServers []MCPServer
	// Folders are more folders the agent may work in.
	Folders []string
	// Deny are permission rules in Claude Code's own form. They hold also for
	// what the owner's own settings allow.
	Deny []string
	// Tools, when not nil, are the only built-in tools. Without are tools that
	// are taken away.
	Tools, Without []string
}

// NewClaude returns an unstarted session driver for Claude Code over its
// adapter. It is also a chattransport.Configurer and a chattransport.Answerer.
//
// The driver puts every request on Events and answers none. What the owner's
// Claude Code settings allow is not asked, except where Deny forbids it.
func NewClaude(o ClaudeOptions, d chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	if strings.TrimSpace(o.Model) == "" {
		return nil, errors.New("a conversation with Claude Code needs the name of a model")
	}
	mode := o.Mode
	if mode == "" {
		mode = claudeAsks
	}
	limits := &claudeLimitCache{record: usage.RecordClaudeRateLimit}
	return &claudeSession{model: o.Model, Session: New(Options{
		Name: claudeName, Provider: "claude", Version: o.Version,
		MCPServers:   o.MCPServers,
		Folders:      o.Folders,
		KnownResume:  true,
		Copies:       true,
		Meta:         o.meta(),
		SystemPrompt: o.Instructions,
		Repeat:       true, // the adapter keeps none of it with the session
		Choices:      []chattransport.Choice{{Option: chattransport.OptionMode, Value: mode}},
		SignIn:       claudeSignIn,
		Questions:    true,
		OwnAnswer:    "_custom",
		Steer:        SessionSteering(claudeName),
		Helpers:      &Helpers{Capability: "subagent-transcript", Parent: claudeParent},
		ToolName:     claudeTool,
		Limits:       &Limits{Main: "plan", From: "claude session", Window: claudeLimit, Changed: limits.changed},
		ReadsAccount: true,
	}, d)}, nil
}

// meta are the settings that the adapter hands to Claude Code. The permission
// mode is not among them: the adapter ignores it there.
func (o ClaudeOptions) meta() map[string]any {
	options := map[string]any{
		"model": o.Model,
		// Only the servers of the session: none from the project, the owner's
		// configuration or the account.
		"strictMcpConfig": true,
		// Takes the mode that asks nobody out of the list.
		"allowDangerouslySkipPermissions": false,
	}
	if o.Level != "" {
		options["effort"] = o.Level
	}
	if len(o.Deny) > 0 {
		options["settings"] = map[string]any{"permissions": map[string]any{"deny": o.Deny}}
	}
	if o.Tools != nil {
		options["tools"] = o.Tools
	}
	if len(o.Without) > 0 {
		options["disallowedTools"] = o.Without
	}
	return map[string]any{"claudeCode": map[string]any{"options": options}}
}

// claudeSession also looks at the model that a new process reports.
type claudeSession struct {
	*Session
	model string // the one Marshal named
}

func (c *claudeSession) Start(ctx context.Context, s chattransport.Session) error {
	if err := c.Session.Start(ctx, s); err != nil {
		return err
	}
	return c.confirm()
}

func (c *claudeSession) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	if err := c.Session.Resume(ctx, ref); err != nil {
		return err
	}
	return c.confirm()
}

// confirm ends a session that is with another model, before it gets a message.
func (c *claudeSession) confirm() error {
	c.mu.Lock()
	reported := c.cur.known.facts.Model
	c.mu.Unlock()
	err := claudeModelFits(c.model, reported)
	if err != nil {
		_ = c.Close()
		return chattransport.Refuse(err)
	}
	return nil
}

// claudeModelFits compares families and not names: the adapter answers with its
// own name for a model, "opus" for "claude-opus-5-5". A name without a family,
// such as "default", says nothing against the model that was named.
func claudeModelFits(named string, reported chattransport.ModelFacts) error {
	if reported.Current == "" {
		return fmt.Errorf("%w: %s does not say which model it uses; chosen was %q", chattransport.ErrNotOffered, claudeName, named)
	}
	runs := claudeFamily(reported.Current)
	for _, m := range reported.List {
		if runs == "" && m.ID == reported.Current {
			runs = claudeFamily(m.Name)
		}
	}
	if want := claudeFamily(named); runs != "" && runs != want && (want != "" || runs == "fable") {
		return fmt.Errorf("%w: %s uses model %q; chosen was %q", chattransport.ErrNotOffered, claudeName, reported.Current, named)
	}
	return nil
}

func claudeFamily(model string) string {
	model = strings.ToLower(model)
	for _, family := range []string{"fable", "opus", "sonnet", "haiku"} {
		if strings.Contains(model, family) {
			return family
		}
	}
	return ""
}

// ClaudeToolName is the PermissionAsk.ToolName of a tool of an MCP server. As
// with AgyToolName, only the whole name says whose tool it is.
func ClaudeToolName(server, tool string) string { return "mcp__" + server + "__" + tool }

type claudeMeta struct {
	Claude struct {
		Tool   string `json:"toolName"`
		Parent string `json:"parentToolUseId"`
	} `json:"claudeCode"`
}

func claudeTool(meta json.RawMessage) string {
	var in claudeMeta
	_ = json.Unmarshal(meta, &in)
	return in.Claude.Tool
}

func claudeParent(meta json.RawMessage) string {
	var in claudeMeta
	_ = json.Unmarshal(meta, &in)
	return in.Claude.Parent
}

// claudeLimit keeps the second weekly limit of the plan apart from the first,
// which has the same length.
func claudeLimit(pool, meter string, w usage.Window) (usage.Window, bool) {
	if pool == "plan" && meter == "seven_day_overage_included" {
		w.Label = claudeWeek + "-with-extra"
	}
	return w, true
}

// claudeLimitCache hands the limits to the cache from which the Board reads
// Claude's limits when it has no newer figures. The cache is a file, so it is
// written apart from the reading of the agent, and only the newest report.
type claudeLimitCache struct {
	record func(line []byte)

	mu      sync.Mutex
	next    []byte
	writing bool
}

func (c *claudeLimitCache) changed(q usage.Quota) {
	line := claudeLimitEvent(q)
	if line == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next = line; c.writing {
		return
	}
	c.writing = true
	go func() {
		for {
			c.mu.Lock()
			line := c.next
			c.next = nil
			c.writing = line != nil
			c.mu.Unlock()
			if line == nil {
				return
			}
			c.record(line)
		}
	}()
}

// claudeLimitEvent writes the two limits of the plan as the line in which Claude
// Code itself reports them. nil means that neither is known.
func claudeLimitEvent(q usage.Quota) []byte {
	type window struct {
		Used     float64 `json:"utilization"` // of 1
		ResetsAt int64   `json:"resetsAt"`
		Status   string  `json:"status"`
	}
	windows := map[string]window{}
	for _, w := range q.Windows {
		name := map[string]string{claudeFiveHours: "five_hour", claudeWeek: "seven_day"}[w.Label]
		if name == "" || w.LimitID != "" || !w.Known() || w.ResetPassed(time.Now()) {
			continue
		}
		status := "allowed"
		if w.LeftPercent <= 0 {
			status = "rejected"
		}
		windows[name] = window{Used: (100 - w.LeftPercent) / 100, ResetsAt: w.ResetsAt.Unix(), Status: status}
	}
	if len(windows) == 0 {
		return nil
	}
	line, err := json.Marshal(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"unifiedWindows": windows}})
	if err != nil {
		return nil
	}
	return line
}
