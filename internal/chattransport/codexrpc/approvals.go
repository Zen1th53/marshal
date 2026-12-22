package codexrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	askCommand     = "item/commandExecution/requestApproval"
	askFiles       = "item/fileChange/requestApproval"
	askPermissions = "item/permissions/requestApproval"
	askServer      = "mcpServer/elicitation/request"

	codeInvalidParams = -32602
)

// approvalRequests are the questions of Codex that reach the owner. Codex gets
// an error for every other one.
var approvalRequests = []string{askCommand, askFiles, askPermissions, askServer}

// Tool names that the rest of Marshal knows. A request that is not exactly one
// shell command or file change must not use them: the owner's standing
// permission for a command would then cover it.
const (
	toolShell = "shell"
	toolPatch = "apply_patch"
)

// pendingAsk is an approval Codex waits for. The answers are for this one time;
// one that Codex would remember is never sent.
type pendingAsk struct {
	id      string
	request *ServerRequest
	turn    *turn // the owner's running turn, when there was one
	own     bool  // it is of this conversation's own thread

	yes, no any
	never   any // nobody decided, and nobody will
}

// dismiss tells Codex that nobody will decide. It does not wait.
func (a *pendingAsk) dismiss() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
		defer cancel()
		_ = a.request.Respond(ctx, a.never) // it fails only with the connection
	}()
}

// put hands an answer to the writer without waiting, so the caller can hold
// Session.mu: an interrupt that comes afterwards is also written afterwards.
// wait says what became of it, under the rules of ServerRequest.Respond.
func (a *pendingAsk) put(ctx context.Context, reply any) (wait func() error, err error) {
	r := a.request
	raw, err := json.Marshal(reply)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	f, err := encode(answer{ID: r.id, Result: raw})
	if err != nil {
		return nil, err
	}
	if !r.answered.CompareAndSwap(false, true) {
		return nil, ErrAnswered
	}
	reopen := func(err error) error {
		if errors.Is(err, ErrNotSent) {
			r.answered.Store(false)
		}
		return err
	}
	if err := r.client.enqueue(ctx, f, 0, nil); err != nil {
		return nil, reopen(err)
	}
	return func() error {
		select {
		case <-f.written:
			return nil
		case <-ctx.Done():
			return reopen(f.unsent(ctx.Err()))
		case <-r.client.Lost():
		}
		select {
		case <-f.written:
			return nil
		default:
			return reopen(f.unsent(r.client.Err()))
		}
	}, nil
}

type change struct {
	Path string `json:"path"`
	Kind struct {
		Type string `json:"type"`
		Move string `json:"move_path,omitempty"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

// describeChanges names every file. The count comes first, because the end can
// be cut off where it is shown.
func describeChanges(changes []change) string {
	files := make([]string, 0, len(changes))
	for _, c := range changes {
		kind := c.Kind.Type
		if kind == "" {
			kind = "change"
		}
		file := kind + " " + c.Path
		if c.Kind.Move != "" {
			file += " and move it to " + c.Kind.Move
		}
		files = append(files, file)
	}
	switch len(files) {
	case 0:
		return "file changes that Codex did not list"
	case 1:
		return files[0]
	}
	return fmt.Sprintf("%d files: %s", len(files), strings.Join(files, ", "))
}

// asked puts an approval request on the stream. Everything Codex said before it
// was handled already, so the card can say what it is about.
func (g *generation) asked(m Message, own bool) {
	ask, call, answers, err := g.card(m)
	if err != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
			defer cancel()
			_ = m.Request.Reject(ctx, codeInvalidParams, err.Error())
		}()
		g.event(nil, chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: "Codex asked for an approval that Marshal cannot read, so it was not given"})
		return
	}
	answers.request, answers.own = m.Request, own
	var t *turn
	if own {
		t = g.running(m)
	}
	s := g.s
	s.mu.Lock()
	if !own {
		t = g.turn // a sub-agent works for the turn that runs
	}
	answers.turn = t
	switch {
	case g.over:
		s.mu.Unlock()
		return
	case t != nil && t.stopping:
		s.mu.Unlock()
		answers.dismiss()
		return
	case answers.yes == nil:
		s.mu.Unlock()
		answers.dismiss()
		g.event(t, chattransport.Event{Kind: chattransport.EventError, IsError: true, Text: ask.Summary})
		return
	}
	g.askSeq++
	ask.ID = fmt.Sprintf("ask-%d-%d", g.number, g.askSeq)
	ask.Provider = "codex"
	answers.id = ask.ID
	g.asks[ask.ID] = answers
	s.mu.Unlock()
	o := chattransport.Observation{Call: call, Ask: &ask}
	if t != nil {
		o.Turn = t.owner
	}
	g.emit(o)
}

func decision(word string) map[string]string { return map[string]string{"decision": word} }

// card says what a request is about and how it is answered. Without a yes it
// cannot be put to the owner, and the summary says why.
func (g *generation) card(m Message) (ask chattransport.PermissionAsk, call string, answers *pendingAsk, err error) {
	var in struct {
		ItemID  string `json:"itemId"`
		Reason  string `json:"reason"`
		Kind    string `json:"kind"`
		Command string `json:"command"`
		Network *struct {
			Host     string `json:"host"`
			Protocol string `json:"protocol"`
		} `json:"networkApprovalContext"`
		GrantRoot   string          `json:"grantRoot"`
		Permissions json.RawMessage `json:"permissions"`
		More        json.RawMessage `json:"additionalPermissions"`

		Server  string `json:"serverName"`
		Message string `json:"message"`
		Mode    string `json:"mode"`
		Schema  struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(m.Params, &in); err != nil || in.ItemID == "" && m.Method != askServer {
		return ask, "", nil, errors.New("unreadable approval request")
	}
	known := g.items[m.ThreadID+"\x00"+in.ItemID]
	// Marshal's own fields come beside the whole request, so the card can show
	// everything Codex said.
	fields := map[string]any{"request": m.Params}
	if in.Reason != "" {
		fields["reason"] = in.Reason
	}
	answers = &pendingAsk{yes: decision("accept"), no: decision("decline"), never: decision("cancel")}
	var text string
	switch m.Method {
	case askCommand:
		if in.Command == "" {
			in.Command = known.Command
		}
		switch {
		case in.Network != nil:
			ask.ToolName = "network access"
			text = fmt.Sprintf("connect to %s (%s)", in.Network.Host, in.Network.Protocol)
			if in.Command != "" {
				text += " for: " + in.Command
			}
		case in.Kind != "" && in.Kind != "command":
			ask.ToolName = "codex " + chattransport.OneLine(in.Kind, 40)
			text = in.Command
			if in.Kind == "writeStdin" {
				ask.ToolName, text = "terminal input", "type into a running command: "+in.Command
			}
		case in.Command == "":
			ask.ToolName, text = "unnamed command", "a command that Codex did not name"
		default:
			ask.ToolName, text = toolShell, in.Command
			fields["command"] = in.Command
		}
		if len(in.More) > 0 && !isNull(in.More) {
			// A yes also gives these, so it is not an ordinary command, and
			// they come first where the end can be cut off.
			if ask.ToolName == toolShell {
				ask.ToolName = "command with more permissions"
			}
			delete(fields, "command")
			text = "with more permissions " + string(in.More) + ": " + text
		}
	case askFiles:
		ask.ToolName, text = toolPatch, describeChanges(known.Changes)
		fields["changes"] = known.Changes
		if in.GrantRoot != "" {
			text = "write anywhere under " + in.GrantRoot + " until the session ends; " + text
		} else if c := known.Changes; len(c) == 1 && c[0].Kind.Move == "" {
			fields["file_path"] = c[0].Path
		}
	case askPermissions:
		if len(in.Permissions) == 0 || isNull(in.Permissions) {
			return ask, "", nil, errors.New("unreadable approval request")
		}
		ask.ToolName = "more permissions"
		text = "until this turn ends: " + string(in.Permissions)
		answers.yes = map[string]any{"permissions": in.Permissions, "scope": "turn"}
		answers.no = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
		answers.never = answers.no
	case askServer:
		server := chattransport.OneLine(in.Server, 80)
		ask.ToolName, text = "tool server "+server, in.Message
		answers.yes = map[string]any{"action": "accept", "content": map[string]any{}}
		answers.no = map[string]any{"action": "decline"}
		answers.never = map[string]any{"action": "cancel"}
		if in.Mode != "form" || len(in.Schema.Properties)+len(in.Schema.Required) > 0 {
			// It wants more than a yes, and Marshal has no form for it.
			answers.yes = nil
			text = "The tool server " + server + " asked a question that Marshal cannot show, so it got no answer: " + in.Message
		}
	}
	if ask.ToolName != toolShell {
		fields["description"] = text
	}
	limit := summaryLimit
	if answers.yes == nil {
		limit = endTextLimit
	}
	ask.Summary = chattransport.OneLine(text, limit)
	ask.Input, err = json.Marshal(fields)
	return ask, in.ItemID, answers, err
}

// takeAsksLocked removes the requests that match.
func (g *generation) takeAsksLocked(match func(*pendingAsk) bool) []*pendingAsk {
	var taken []*pendingAsk
	for _, id := range slices.Sorted(maps.Keys(g.asks)) {
		if a := g.asks[id]; match(a) {
			taken = append(taken, a)
			delete(g.asks, id)
		}
	}
	return taken
}

// resolved closes a request that Codex settled by itself.
func (g *generation) resolved(m Message) {
	var in struct {
		ID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(m.Params, &in) != nil || len(in.ID) == 0 {
		return
	}
	g.s.mu.Lock()
	taken := g.takeAsksLocked(func(a *pendingAsk) bool { return string(a.request.id) == string(in.ID) })
	g.s.mu.Unlock()
	for _, a := range taken {
		g.withdrawn(a.turn, a.id)
	}
}

// Decide answers for this one time only. The protocol cannot carry
// Decision.Message.
func (s *Session) Decide(ctx context.Context, ask chattransport.PermissionAsk, answer chattransport.Decision) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	a := g.asks[ask.ID]
	if a == nil || a.turn != nil && a.turn.stopping {
		s.mu.Unlock()
		return chattransport.Refuse(fmt.Errorf("%w: %s", chattransport.ErrNotPending, ask.ID))
	}
	reply := a.no
	if answer.Allow {
		reply = a.yes
	}
	wait, err := a.put(ctx, reply)
	if err == nil {
		delete(g.asks, ask.ID)
	}
	s.mu.Unlock()
	if err == nil {
		err = wait()
	}
	if errors.Is(err, ErrNotSent) {
		s.mu.Lock()
		interrupted := a.turn != nil && a.turn.stopping
		if !g.over && !interrupted {
			g.asks[ask.ID] = a // it still waits
		}
		if interrupted {
			a.turn.dropped = append(a.turn.dropped, a.id)
		}
		s.mu.Unlock()
		if interrupted {
			a.dismiss()
		}
	}
	return verdict("the answer to "+ask.ID, err)
}
