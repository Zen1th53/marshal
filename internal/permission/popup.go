// Package permission renders operator decisions. Model strings are display data.
package permission

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
)

const OwnerDeliveryKind = "owner-delivery"

type Request struct {
	// OwnerConfirmation reserves the request for the owner.
	OwnerConfirmation bool `json:",omitempty"`
	// PlanChange marks an owner card for a major amendment of an approved plan:
	// the owner decides it, and the card says it is a change to the plan, not a
	// reduced-review approval.
	PlanChange bool `json:",omitempty"`
	// ReadOncePath is the resolved credential target. ReadOnceUntil is its
	// decision deadline in Unix nanoseconds.
	ReadOncePath     string `json:",omitempty"`
	ReadOnceUntil    int64  `json:",omitempty"`
	SourceLaunch     string `json:",omitempty"`
	SourceOccurrence string `json:",omitempty"`
	// ApprovalBinding retains an opaque reviewed snapshot across popup recovery.
	ApprovalBinding                                 string `json:",omitempty"`
	ProposalID                                      string `json:",omitempty"`
	Kind, Object, Scope, Who, Reason, RunID, TaskID string
	// Detail carries the technical scope (IDs, revisions, digests) kept for the
	// audit record and deduplication. It is never rendered to the operator.
	Detail string `json:",omitempty"`
	// ContinuationProvider binds a read decision to its proposed importer.
	// It is independent of task identity and included in evidence and deduplication.
	ContinuationProvider string
}

func (r Request) IsSettingProposal() bool {
	return r.Kind == "marshal-command" && strings.HasPrefix(r.Object, "/marshal settings ")
}

func (r Request) IsSettingRaise() bool {
	return r.IsSettingProposal() && r.OwnerConfirmation
}

func (r Request) IsRunResume() bool {
	return r.Kind == "marshal-command" && r.Object == "continue"
}

// RequiresOwnerDecision also recognizes requests saved before they carried an
// explicit owner confirmation flag.
func (r Request) RequiresOwnerDecision() bool {
	return r.OwnerConfirmation || r.ReadOncePath != "" || r.Kind == OwnerDeliveryKind ||
		r.Kind == "project-contract" || r.IsRunResume()
}

func (r Request) ReadOnceExpired(now time.Time) bool {
	return r.ReadOncePath != "" && now.UnixNano() >= r.ReadOnceUntil
}

func (r Request) Key() string {
	key := r.Kind + "\x00" + r.Object + "\x00" + r.Scope + "\x00" + r.Who + "\x00" + r.RunID + "\x00" + r.TaskID + "\x00" + r.ContinuationProvider + "\x00" + r.ApprovalBinding + "\x00" + r.Detail
	if r.OwnerConfirmation {
		key += "\x00owner-confirmation"
	}
	if r.PlanChange {
		key += "\x00plan-change"
	}
	if r.ReadOncePath != "" {
		key += "\x00" + r.ReadOncePath
	}
	if r.SourceLaunch != "" {
		key += "\x00" + r.SourceLaunch + "\x00" + r.SourceOccurrence
	}
	return key
}

const MaxPopupItems = 5

func Render(requests []Request) (string, error) {
	var b strings.Builder
	ownerCredential := false
	b.WriteString("Permission request\n\n")
	for _, request := range requests {
		if request.Kind == "network" {
			b.WriteString("Network access: this worker run only\n")
			break
		}
	}
	for i, r := range requests {
		if r.ContinuationProvider != "" && (r.Kind != "read" || (r.ContinuationProvider != "codex" && r.ContinuationProvider != "claude")) {
			return "", fmt.Errorf("unknown continuation provider")
		}

		for _, s := range []string{r.Object, r.Scope, r.Who, r.RunID, r.TaskID, r.Detail, r.ReadOncePath} {
			if strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) {
				return "", fmt.Errorf("unsafe permission metadata")
			}
		}
		if i >= MaxPopupItems {
			continue
		}
		if r.Kind == "credential" || r.Kind == "credential-bound" {
			ownerCredential = ownerCredential || r.OwnerConfirmation
			names := map[string]string{"codex": "Codex", "claude": "Claude Code", "opencode": "OpenCode"}
			name, ok := names[r.Object]
			if !ok {
				name, ok = privateCredentialDisplayName(r.Object)
			}
			if !ok {
				return "", fmt.Errorf("unknown credential provider")
			}
			if r.Kind == "credential-bound" {
				reason := strings.Map(func(c rune) rune {
					if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
						return ' '
					}
					return c
				}, r.Reason)
				if runes := []rune(reason); len(runes) > 100 {
					reason = string(runes[:100]) + "…"
				}
				fmt.Fprintf(&b, "%d. Allow your %s sign-in through MARSHAL's credential broker? The worker never sees the token.\nScope and duration: %s\nPurpose: %s\n", i+1, name, r.Scope, reason)
			} else {
				fmt.Fprintf(&b, "%d. Allow governed workers to use your %s sign-in through MARSHAL's credential broker? The worker never sees the token.\nScope and duration: this project, until revoked\n", i+1, name)
			}
			continue
		}
		// Control characters in untrusted reasons cannot change the terminal layout.
		reason := strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return ' '
			}
			return c
		}, r.Reason)
		if runes := []rune(reason); len(runes) > 100 {
			reason = string(runes[:100]) + "…"
		}
		if r.Kind == "network" {
			who := []rune(r.Who)
			if len(who) > 12 {
				who = append(append(who[:6:6], '…'), who[len(who)-6:]...)
			}
			fmt.Fprintf(&b, "%d. %s · Run: %s · Task: %s · Who: %s\n", i+1, r.Object, r.RunID, r.TaskID, string(who))
			continue
		}
		speaker := "The Marshal"
		if r.Who == "Local request (unverified)" {
			speaker = "The local request"
		}
		object := r.Object
		if r.ReadOncePath != "" && r.ReadOncePath != r.Object {
			object += " → " + r.ReadOncePath
		}
		fmt.Fprintf(&b, "%d. %s\nScope and duration: %s\nWho asks: %s · %s says: \"%s\"\n", i+1, object, r.Scope, r.Who, speaker, reason)
	}
	if len(requests) > MaxPopupItems {
		fmt.Fprintf(&b, "and %d more (require separate decisions)\n\n", len(requests)-MaxPopupItems)
	}
	if ownerCredential {
		b.WriteString("A = Allow   D = Deny\n")
		b.WriteString("D blocks credential use until you allow it. Esc or timeout dismisses this request.\n")
	} else if len(requests) == 1 && requests[0].ReadOncePath != "" {
		b.WriteString("Enter/y = Allow once   n = Deny   Timeout = Deny\n")
	} else {
		b.WriteString("A = Allow   D = Deny\n")
		b.WriteString("Esc, D, n, Enter, other non-navigation keys or timeout = Deny\n")
	}
	b.WriteString("F7/F8/F9/F11/F12 navigate; request stays pending · Time remaining: -- s\n")
	return b.String(), nil
}

// OperatorDenySource marks a deliberate owner credential denial in the audit.
const OperatorDenySource = "operator deny"

// Queue deduplicates pending requests, preserving their order for batch display.
// Taken-over worker panes hold the entire queue until the operator returns.
type Queue struct {
	mu      sync.Mutex
	pending []Request
	keys    map[string]bool
}

func (q *Queue) Add(r Request) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.keys == nil {
		q.keys = map[string]bool{}
	}
	if q.keys[r.Key()] {
		return
	}
	q.keys[r.Key()] = true
	q.pending = append(q.pending, r)
}
func (q *Queue) Take(busy bool) []Request {
	q.mu.Lock()
	defer q.mu.Unlock()
	if busy {
		return nil
	}
	out := q.pending
	q.pending = nil
	q.keys = nil
	return out
}

func (q *Queue) Empty() bool { q.mu.Lock(); defer q.mu.Unlock(); return len(q.pending) == 0 }
