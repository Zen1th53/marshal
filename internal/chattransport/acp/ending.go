package acp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// closeWait is how long an agent may use to close its session before its
	// input ends.
	closeWait = 2 * time.Second
	// lastLines is how much of its error output is shown when it died.
	lastLines = 20
)

// closeSession lets the agent end its session and what it started for it. A turn
// that still runs keeps no end of its own: the process ends inside it.
func (g *generation) closeSession(ctx context.Context) {
	g.s.mu.Lock()
	ask := g.ready && g.closes && !g.leaving
	g.leaving = g.leaving || ask
	g.s.mu.Unlock()
	if !ask {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, closeWait)
	defer cancel()
	_, _ = g.client.call(ctx, "session/close", map[string]string{"sessionId": g.id})
}

// lastWords shows the end of the error output of a process that died, as the
// output of a call: a reason can need more than the one line of the exit.
func (g *generation) lastWords(turn chattransport.TurnID) {
	p, ok := g.proc.(interface{ Diagnostics() string })
	if !ok || turn == "" || g.ended == nil {
		return
	}
	lines := strings.Split(strings.TrimSpace(p.Diagnostics()), "\n")
	if len(lines) < 2 {
		return // the exit has it
	}
	lines = lines[max(0, len(lines)-lastLines):]
	id := fmt.Sprintf("exit-%d", g.number)
	about := "what " + g.s.options.Name + " wrote before it ended"
	g.event(turn, chattransport.Event{Kind: chattransport.EventToolUse, ToolID: id, ToolName: "last messages", ToolInput: about, EventRecord: chattransport.LineRecord(about)})
	g.event(turn, chattransport.Event{Kind: chattransport.EventToolResult, ToolID: id, IsError: true, Text: chattransport.OneLine(lines[len(lines)-1], maxFailure),
		EventRecord: chattransport.OutputRecord(strings.Join(lines, "\n"))})
}
