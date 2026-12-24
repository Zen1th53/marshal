package app

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// The answers a provider's permission request offers.
const (
	SessionDecisionAllow = "allow"
	SessionDecisionDeny  = "deny"
)

// maxDecisionSummary bounds the saved description of a tool call, in runes. The
// whole input stays with the waiting request in memory.
const maxDecisionSummary = 1000

// HostDecisionFacts reads the present state of the work a decision is about:
// the session's running provider process and, where the decision names them, the
// revision and the tree. If something cannot be read it returns an error, and
// the answer is refused.
type HostDecisionFacts func(context.Context, hostlog.Decision) (hostlog.DecisionFacts, error)

// HostSessionDecisions puts questions of the host's sessions to the project's
// owner. Terminal and Web answer through the same instance.
//
// Only an authenticated owner answers. Waiting, a lost client or an ended
// context never grants or refuses anything.
type HostSessionDecisions struct {
	runtime *Runtime
	log     *hostlog.Decisions
	epoch   string
	owner   string
	project string
	facts   HostDecisionFacts
	// mask hides the values that a conversation knows to be secret, whatever
	// they look like. It is nil for questions of no conversation.
	mask func(string) string
}

// Masking is h for the questions of one conversation: what is saved of them goes
// through mask too.
func (h *HostSessionDecisions) Masking(mask func(string) string) *HostSessionDecisions {
	masking := *h
	masking.mask = mask
	return &masking
}

// SessionDecisionRequest is one of Marshal's own questions.
type SessionDecisionRequest struct {
	// ID names this question at this revision, so that asking again after a
	// lost reply finds it instead of asking twice.
	ID, Session string
	// Revision and Tree are the state that Subject describes.
	Revision, Tree string
	// Subject is the exact content the owner decides about. Only its digest
	// is saved.
	Subject []byte
	// Question is what the owner reads. It is masked before it is saved.
	Question string
	Choices  []string
}

// SessionDecisionAnswer is what a terminal or a browser sends back. Shown is the
// binding of the question it displayed.
type SessionDecisionAnswer struct {
	ID      string
	Shown   hostlog.DecisionBinding
	Choice  string
	Message string
	Surface string // "terminal" or "web": a label, never an identity
}

// NewHostSessionDecisions needs the owner's context. The journal must have been
// opened for this project.
func (r *Runtime) NewHostSessionDecisions(ctx context.Context, journal *hostlog.Store, facts HostDecisionFacts) (*HostSessionDecisions, error) {
	owner, err := r.decisionOwner(ctx)
	if err != nil {
		return nil, err
	}
	if journal == nil || facts == nil {
		return nil, errors.New("session decisions need a journal and a reader of the present state")
	}
	log, err := journal.Decisions(ctx)
	if err != nil {
		return nil, err
	}
	return &HostSessionDecisions{runtime: r, log: log, epoch: journal.HostEpoch(), owner: owner.ID(), project: owner.ProjectID(), facts: facts}, nil
}

// decisionOwner accepts only the identity this runtime's local control gave out.
func (r *Runtime) decisionOwner(ctx context.Context) (auth.LocalPrincipal, error) {
	p, ok := auth.LocalFromContext(ctx)
	if r == nil || !ok || ctx.Value(localControlKey{}) != r || p.ProjectID() != r.ProjectIdentity() {
		return auth.LocalPrincipal{}, fmt.Errorf("%w: only the project's owner decides", authz.ErrDenied)
	}
	return p, nil
}

// decisionInputDigest covers the exact bytes. Each part is preceded by its length, so
// that no two different lists of parts look the same.
func decisionInputDigest(parts ...[]byte) string {
	sum := sha256.New()
	for _, part := range parts {
		_, _ = sum.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
		_, _ = sum.Write(part)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func maskDecisionText(text string) string {
	masked, _ := security.NewFirewall(security.FirewallConfig{}).Redact(redaction.StripDiagnosticControls(text))
	return strings.ToValidUTF8(masked, "\uFFFD")
}

// describeToolInput is the saved description of a tool call: the one field that
// says what the call does, masked, and the names of the others. Without such a field it names the fields and
// not their values, because a bare value gives the mask nothing to recognize.
func describeToolInput(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return "input without named fields"
	}
	if fields != nil && len(fields) == 0 {
		return "this tool takes no input"
	}
	for _, name := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
		if text, ok := fields[name].(string); ok && strings.TrimSpace(text) != "" {
			// Mask before lines are joined and the end is cut off: a secret
			// that lost its shape is not recognized.
			also := otherToolFields(fields, name)
			return chattransport.OneLine(maskDecisionText(text), maxDecisionSummary-len([]rune(also))) + also
		}
	}
	if places := toolPlaces(fields); places != "" {
		return chattransport.OneLine(maskDecisionText(places), maxDecisionSummary)
	}
	names := strings.Join(slices.Sorted(maps.Keys(fields)), ", ")
	return chattransport.OneLine(maskDecisionText("fields: "+names), maxDecisionSummary)
}

// How much of the changes stands on a card.
const (
	maxCardChanges = 40  // lines
	maxCardLine    = 200 // characters of one of them
)

// describeToolChanges is the beginning of the changes that a request to change
// files would make, masked, each line after a line break. It is empty for every
// other request.
func describeToolChanges(input json.RawMessage) string {
	var fields struct {
		Changes []struct {
			Path string `json:"path"`
			Diff string `json:"diff"`
		} `json:"changes"`
	}
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	var lines []string
	for _, c := range fields.Changes {
		diff := strings.TrimRight(maskDecisionText(c.Diff), "\n")
		if diff == "" {
			continue
		}
		if len(fields.Changes) > 1 {
			lines = append(lines, chattransport.OneLine(maskDecisionText(c.Path), maxCardLine))
		}
		for _, line := range strings.Split(diff, "\n") {
			if strings.HasPrefix(line, "@@") {
				continue // the numbers say nothing here
			}
			if r := []rune(line); len(r) > maxCardLine {
				line = string(r[:maxCardLine]) + "…"
			}
			lines = append(lines, line)
		}
		if len(lines) > maxCardChanges {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxCardChanges {
		lines = append(lines[:maxCardChanges], "…")
	}
	return "\n" + strings.Join(lines, "\n")
}

// toolPlaces are the files of a call that names them only as its places, and
// what it says it does with them. A long list says how many there are.
func toolPlaces(fields map[string]any) string {
	list, _ := fields["locations"].([]any)
	var paths []string
	for _, one := range list {
		place, _ := one.(map[string]any)
		if path, _ := place["path"].(string); strings.TrimSpace(path) != "" {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	title, _ := fields["title"].(string)
	if title == "" {
		title = "Files"
	}
	if len(paths) > 1 {
		title += fmt.Sprintf(" (%d)", len(paths))
	}
	return title + ": " + strings.Join(paths, ", ")
}

// otherToolFields names what a described call has besides the field shown, so
// that the owner does not take that one for the whole call.
func otherToolFields(fields map[string]any, shown string) string {
	repeated := map[string]bool{shown: true}
	everywhere := ""
	switch {
	case shown == "command":
		repeated["description"] = true // next to a command it says nothing about what runs
	case shown == "file_path" && oneFileChange(fields):
		// These repeat the changes, which stand below on the card.
		for _, name := range []string{"changes", "description", "request", "old_string", "new_string", "content", "replace_all"} {
			repeated[name] = true
		}
		if fields["replace_all"] == true {
			everywhere = " (everywhere in the file)"
		}
	}
	var others []string
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if !repeated[name] {
			others = append(others, name)
		}
	}
	if len(others) == 0 {
		return everywhere
	}
	return everywhere + " (also: " + chattransport.OneLine(maskDecisionText(strings.Join(others, ", ")), 200) + ")"
}

// oneFileChange reports a request that shows the change of the named file and of
// no other. The change can have the full path of a file named in the project.
func oneFileChange(fields map[string]any) bool {
	changes, _ := fields["changes"].([]any)
	if len(changes) != 1 {
		return false
	}
	change, _ := changes[0].(map[string]any)
	diff, _ := change["diff"].(string)
	path, _ := change["path"].(string)
	file, _ := fields["file_path"].(string)
	return file != "" && (path == file || strings.HasSuffix(path, "/"+strings.TrimPrefix(file, "./"))) && strings.TrimSpace(diff) != ""
}

// maskToolInput applies mask to every text in a tool's input, for a description
// of it. The names of the fields stay. It comes before the description is cut
// off: a part of a secret is not recognized.
func maskToolInput(input json.RawMessage, mask func(string) string) json.RawMessage {
	var value any
	if mask == nil || json.Unmarshal(input, &value) != nil {
		return input
	}
	var walk func(any) any
	walk = func(value any) any {
		switch value := value.(type) {
		case string:
			return mask(value)
		case []any:
			for i := range value {
				value[i] = walk(value[i])
			}
		case map[string]any:
			for name := range value {
				value[name] = walk(value[name])
			}
		}
		return value
	}
	masked, err := json.Marshal(walk(value))
	if err != nil {
		return nil // described as an input without fields
	}
	return masked
}

// AskProvider records a permission request that a driver put on its stream.
// revision is the revision of the work it belongs to, or empty.
//
// It is not bound to the tree: files change all the time while agents work. It
// ends with its process, and it is bound to that one tool call and its exact
// input. After an error the request is not recorded and nobody can grant it.
func (h *HostSessionDecisions) AskProvider(ctx context.Context, session, revision string, seen chattransport.Observation) (hostlog.Decision, error) {
	if seen.Ask == nil {
		return hostlog.Decision{}, errors.New("the observation is not a permission request")
	}
	ask := *seen.Ask
	q := hostlog.DecisionQuestion{
		ID: decisionInputDigest([]byte("provider request"), []byte(h.epoch), []byte(session), binary.BigEndian.AppendUint64(nil, seen.Generation), []byte(ask.ID)),
		DecisionBinding: hostlog.DecisionBinding{
			Kind: hostlog.DecisionProvider, Owner: h.owner, Project: h.project, Session: session,
			Generation: seen.Generation, Revision: revision, Turn: string(seen.Turn), Call: seen.Call,
			Digest: decisionInputDigest([]byte(ask.Provider), []byte(ask.ToolName), ask.Input),
		},
		Ask:     ask.ID,
		Choices: []string{SessionDecisionAllow, SessionDecisionDeny},
	}
	q.Question = hostlog.Payload(chattransport.OneLine(maskDecisionText(ask.ToolName), 200) + ": " + describeToolInput(maskToolInput(ask.Input, h.mask)))
	now, err := h.facts(ctx, hostlog.Decision{DecisionQuestion: q, State: hostlog.DecisionOpen})
	if err != nil {
		return hostlog.Decision{}, fmt.Errorf("read the present state for a permission request: %w", err)
	}
	if now.Generation != seen.Generation {
		return hostlog.Decision{}, hostlog.ErrDecisionEnded
	}
	return h.log.Open(ctx, q)
}

// AskOwner records one of Marshal's own questions. It stays open across host
// restarts and can only be answered while revision and tree are unchanged.
func (h *HostSessionDecisions) AskOwner(ctx context.Context, r SessionDecisionRequest) (hostlog.Decision, error) {
	if len(r.Subject) == 0 {
		return hostlog.Decision{}, errors.New("a question to the owner needs the content it is about")
	}
	return h.log.Open(ctx, hostlog.DecisionQuestion{
		ID: r.ID,
		DecisionBinding: hostlog.DecisionBinding{
			Kind: hostlog.DecisionMarshal, Owner: h.owner, Project: h.project, Session: r.Session,
			Revision: r.Revision, Tree: r.Tree, Digest: decisionInputDigest(r.Subject),
		},
		Choices:  r.Choices,
		Question: hostlog.Payload(maskDecisionText(r.Question)),
	})
}

// Answer records the owner's answer. Exactly one caller gets no error, and only
// that caller may act on it:
//
//   - For a provider request it calls the driver's Decide once with
//     PermissionAsk{ID: Ask}. A refusal by the driver means that the provider did
//     not get it; after any other error, or a crash, that is unknown. The answer
//     is not sent again in either case.
//   - For Marshal's own question it calls Check right before it acts, because the
//     files can still change after this returns.
//
// The saved message is masked; the caller still has the original.
func (h *HostSessionDecisions) Answer(ctx context.Context, a SessionDecisionAnswer) (hostlog.Decision, error) {
	owner, err := h.runtime.decisionOwner(ctx)
	if err != nil {
		return hostlog.Decision{}, err
	}
	// Whatever a client claims, the answer is by the identity that gave it.
	a.Shown.Owner = owner.ID()
	if h.mask != nil {
		a.Message = h.mask(a.Message)
	}
	answer := hostlog.DecisionAnswer{ID: a.ID, DecisionBinding: a.Shown, Choice: a.Choice, Surface: a.Surface,
		Message: hostlog.Payload(maskDecisionText(a.Message))}

	d, err := h.log.Get(ctx, a.ID)
	if err != nil {
		return hostlog.Decision{}, err
	}
	var now hostlog.DecisionFacts
	// A closed or foreign question is refused below, whatever the state is.
	if d.State == hostlog.DecisionOpen && d.DecisionBinding == a.Shown {
		if now, err = h.facts(ctx, d); err != nil {
			return hostlog.Decision{}, fmt.Errorf("the present state cannot be read, so the answer was not accepted: %w", err)
		}
	}
	return h.log.Answer(ctx, answer, now)
}

// Check returns an answered decision if it still fits the present state.
func (h *HostSessionDecisions) Check(ctx context.Context, id string) (hostlog.Decision, error) {
	d, err := h.log.Get(ctx, id)
	if err != nil {
		return hostlog.Decision{}, err
	}
	now, err := h.facts(ctx, d)
	if err != nil {
		return hostlog.Decision{}, fmt.Errorf("read the present state for a decision: %w", err)
	}
	return h.log.Check(ctx, id, now)
}

// Pending lists what the owner can still answer, oldest first. An empty session
// means all sessions.
func (h *HostSessionDecisions) Pending(ctx context.Context, session string) ([]hostlog.Decision, error) {
	return h.log.Pending(ctx, session)
}

// Withdraw takes a question back, for example because its turn was stopped or
// Marshal asks again about newer work. It never stands for an answer.
func (h *HostSessionDecisions) Withdraw(ctx context.Context, id string) (hostlog.Decision, error) {
	return h.log.Withdraw(ctx, id)
}

// ProcessEnded closes the provider requests of a session up to and including the
// given generation, and all that an earlier host left. Marshal's own questions
// stay open.
func (h *HostSessionDecisions) ProcessEnded(ctx context.Context, session string, generation uint64) ([]hostlog.Decision, error) {
	return h.log.EndRequests(ctx, session, generation)
}
