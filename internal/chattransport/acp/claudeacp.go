package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// claudeAsksNobody is never offered: every request would be granted.
	claudeAsksNobody = "bypassPermissions"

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
	// MCPServers are servers of this session. Claude Code adds those that the
	// project and the owner have set up, unless OnlyMCPServers is set.
	MCPServers     []MCPServer
	OnlyMCPServers bool
	// Folders are more folders the agent may work in.
	Folders []string
	// Deny are permission rules in Claude Code's own form. They hold also for
	// what the owner's own settings allow.
	Deny []string
	// Tools, when not nil, are the only built-in tools. Without are tools that
	// are taken away.
	Tools, Without []string
	// Allowed are tools that Claude Code uses without a question.
	Allowed []string
	// Restricted is Claude Code's option --restricted: no tool that runs commands
	// unless Tools names it, and no settings files of the owner or the project.
	Restricted bool

	// Unattended is a session at which nobody sits: Claude Code cannot ask
	// questions. The agent also passes on ClaudeRecord as it is, each message in
	// a notification ClaudeRawMessage, and Marshal's record of the limits is
	// left to whoever reads that.
	Unattended bool
	// Settings are Claude Code settings for this session, in place of Deny.
	Settings json.RawMessage
	// Servers are more servers of this session, as Claude Code's own
	// configuration describes them.
	Servers map[string]json.RawMessage
}

// ClaudeRawMessage is the notification with a message of Claude Code itself.
const ClaudeRawMessage = "_claude/sdkMessage"

// ClaudeRecord are the types of the messages that the command line prints with
// --output-format stream-json.
var ClaudeRecord = []string{"system", "assistant", "user", "result", "rate_limit_event"}

// NewClaude returns an unstarted session driver for Claude Code over its
// adapter. It is also a chattransport.Configurer and a chattransport.Answerer.
//
// The driver puts every request on Events and answers none. What the owner's
// Claude Code settings allow is not asked, except where Deny forbids it.
func NewClaude(o ClaudeOptions, d chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	c, err := newClaude(o, d, usage.RecordClaudeRateLimit)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func newClaude(o ClaudeOptions, d chattransport.DriverOptions, record func(line []byte)) (*claudeSession, error) {
	if strings.TrimSpace(o.Model) == "" {
		return nil, errors.New("a conversation with Claude Code needs the name of a model")
	}
	mode := o.Mode
	switch mode {
	case "":
		mode = claudeAsks
	case claudeAsksNobody:
		return nil, fmt.Errorf("Marshal does not start Claude Code in the mode %s", mode)
	}
	if o.Unattended {
		record = func([]byte) {}
	}
	limits := &claudeLimitCache{record: record}
	c := &claudeSession{model: o.Model, out: make(chan chattransport.Observation, 512), drain: make(chan chan struct{}), ended: make(chan struct{})}
	c.Session = New(Options{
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
		Questions:    !o.Unattended,
		OwnAnswer:    "_custom",
		Steer:        SessionSteering(claudeName),
		Helpers:      &Helpers{Capability: "subagent-transcript", Parent: claudeParent},
		ToolName:     claudeTool,
		Notices:      true,
		Closes:       true,
		Limits:       &Limits{Main: "plan", From: "claude session", Window: claudeLimit, Changed: limits.changed},
		ReadsAccount: true,
	}, d)
	go c.pass()
	return c, nil
}

// meta are the settings that the adapter hands to Claude Code. The permission
// mode is not among them: the adapter ignores it there.
func (o ClaudeOptions) meta() map[string]any {
	options := map[string]any{
		"model": o.Model,
		// Takes the mode that asks nobody out of the list.
		"allowDangerouslySkipPermissions": false,
	}
	if o.OnlyMCPServers {
		options["strictMcpConfig"] = true
	}
	if o.Level != "" {
		options["effort"] = o.Level
	}
	if len(o.Deny) > 0 {
		options["settings"] = map[string]any{"permissions": map[string]any{"deny": o.Deny}}
	}
	if o.Settings != nil {
		options["settings"] = o.Settings
	}
	if len(o.Servers) > 0 {
		options["mcpServers"] = o.Servers
	}
	if o.Tools != nil {
		options["tools"] = o.Tools
	}
	if len(o.Allowed) > 0 {
		options["allowedTools"] = o.Allowed
	}
	if o.Restricted {
		options["extraArgs"] = map[string]any{"restricted": nil} // an option without a value
		options["settingSources"] = []string{}
		options["settingsDelivery"] = "argv" // the one that --restricted is documented to keep
	}
	if len(o.Without) > 0 {
		options["disallowedTools"] = o.Without
	}
	claude := map[string]any{"options": options}
	if o.Unattended {
		var record []map[string]string
		for _, kind := range ClaudeRecord {
			record = append(record, map[string]string{"type": kind})
		}
		claude["emitRawSDKMessages"] = record
	}
	return map[string]any{"claudeCode": claude}
}

// claudeSession also looks at the model that a new process reports, and puts the
// words of a question in their places.
type claudeSession struct {
	*Session
	model string // the one Marshal named

	out   chan chattransport.Observation
	drain chan chan struct{}
	ended chan struct{} // out is closed
}

func (c *claudeSession) Events() <-chan chattransport.Observation { return c.out }

func (c *claudeSession) Start(ctx context.Context, s chattransport.Session) error {
	if err := c.Session.Start(ctx, s); err != nil {
		return claudeKnows(s.SessionID, err)
	}
	return c.confirm(ctx)
}

func (c *claudeSession) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	if err := c.Session.Resume(ctx, ref); err != nil {
		return claudeKnows(ref.ID, err)
	}
	return c.confirm(ctx)
}

// ErrSessionGone: Claude Code has no record of the session that was to go on.
var ErrSessionGone = errors.New("Claude Code no longer has this conversation")

// claudeKnows names the refusal of a session that Claude Code does not know.
func claudeKnows(session string, err error) error {
	const notFound = -32002
	var refused *rpcError
	if session != "" && errors.As(err, &refused) && refused.Code == notFound {
		return fmt.Errorf("%w: %w", ErrSessionGone, err)
	}
	return err
}

// confirm looks at a session before it gets a message. Without a sign-in the
// adapter opens one all the same, and refuses only the first message; here that
// is no session. One with another model is brought to the named model, or ended.
func (c *claudeSession) confirm(ctx context.Context) error {
	reported, signedOut := c.reported()
	if signedOut {
		_ = c.Close()
		return chattransport.Refuse(fmt.Errorf("%s: %w%s", claudeName, ErrSignIn, c.options.signInHint()))
	}
	err := claudeModelFits(c.model, reported)
	if err == nil {
		c.catchUp()
		return nil
	}
	for _, m := range reported.List {
		if m.ID == c.model || claudeFamily(m.ID) != "" && claudeFamily(m.ID) == claudeFamily(c.model) {
			if c.Configure(ctx, chattransport.Choice{Option: chattransport.OptionModel, Value: m.ID}) == nil {
				reported, _ = c.reported()
				err = claudeModelFits(c.model, reported)
			}
			break
		}
	}
	if err != nil {
		_ = c.Close()
		return chattransport.Refuse(err)
	}
	return nil
}

// Configure returns when what changed with the choice is on Events.
func (c *claudeSession) Configure(ctx context.Context, choice chattransport.Choice) error {
	if choice.Option == chattransport.OptionMode && choice.Value == claudeAsksNobody {
		return chattransport.Refuse(fmt.Errorf("%w: mode %q", chattransport.ErrNotOffered, choice.Value))
	}
	if err := c.Session.Configure(ctx, choice); err != nil {
		return err
	}
	c.catchUp()
	return nil
}

// pass hands the stream on.
func (c *claudeSession) pass() {
	defer close(c.ended)
	defer close(c.out)
	in := c.Session.Events()
	for {
		select {
		case o, ok := <-in:
			if !ok {
				return
			}
			c.hand(o)
		case done := <-c.drain:
			for more := true; more; {
				select {
				case o, ok := <-in:
					if !ok {
						close(done)
						return
					}
					c.hand(o)
				default:
					more = false
				}
			}
			close(done)
		}
	}
}

// catchUp returns when everything the session has already said is on Events.
func (c *claudeSession) catchUp() {
	done := make(chan struct{})
	select {
	case c.drain <- done:
		<-done
	case <-c.ended:
	}
}

func (c *claudeSession) hand(o chattransport.Observation) {
	if o.Ask != nil && len(o.Questions) == 1 {
		o.Questions = []chattransport.Question{claudeQuestion(o.Questions[0], o.Ask.Input)}
	}
	if o.Facts != nil {
		facts := *o.Facts
		facts.Mode.List = slices.DeleteFunc(slices.Clone(facts.Mode.List), func(m chattransport.ModeOption) bool { return m.ID == claudeAsksNobody })
		o.Facts = &facts
	}
	select {
	case c.out <- o:
		return
	default:
	}
	select {
	case c.out <- o:
	case <-c.life.Done():
	}
}

// claudeQuestion gives a question that comes alone its text: the adapter then
// writes it only as the message of the form, and the field has a short label.
func claudeQuestion(q chattransport.Question, form json.RawMessage) chattransport.Question {
	var in struct {
		Message string `json:"message"`
		Schema  struct {
			Properties map[string]struct {
				About string `json:"description"`
			} `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(form, &in) == nil && strings.TrimSpace(in.Message) != "" && strings.TrimSpace(in.Schema.Properties[q.ID].About) == "" {
		q.Text = in.Message
	}
	return q
}

// reported is what the new process said about its model and about the sign-in.
// An account that it says nothing about does not count as signed out.
func (c *claudeSession) reported() (model chattransport.ModelFacts, signedOut bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := c.cur.known
	return known.facts.Model, known.stateKnown && known.facts.SignIn == chattransport.SignedOut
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

// claudeStoppedCall is the end of a call that the owner's Stop reached. Claude
// Code does not hand over what the command had printed by then.
const claudeStoppedCall = "stopped; Claude Code does not pass on what it had printed"

// claudeStopped recognizes the sentence that Claude Code writes to its model in
// place of the output of a call that was stopped.
func claudeStopped(meta json.RawMessage, text string) bool {
	var in struct {
		Claude struct {
			Why string `json:"nonExecutionKind"`
		} `json:"claudeCode"`
	}
	_ = json.Unmarshal(meta, &in)
	return in.Claude.Why == "interrupted" || in.Claude.Why == "cancelled" || strings.HasPrefix(text, "The user doesn't want to proceed with this tool use")
}

// unfenced takes away the marks of a code block that the adapter puts around a
// whole output. A block inside the output keeps its own: the outer marks are
// always longer.
func unfenced(text string) string {
	marks := len(text) - len(strings.TrimLeft(text, "`"))
	if marks < 3 {
		return text
	}
	fence := text[:marks]
	first, rest, ok := strings.Cut(text, "\n")
	inside, closed := strings.CutSuffix(strings.TrimRight(rest, "\n"), fence)
	if !ok || !closed || strings.Contains(first[marks:], "`") || inside != "" && !strings.HasSuffix(inside, "\n") || strings.Contains(inside, fence) {
		return text
	}
	return strings.TrimSuffix(inside, "\n")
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
