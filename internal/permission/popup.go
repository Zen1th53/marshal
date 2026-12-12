// Package permission renders operator decisions. Model strings are display data.
package permission

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/rivo/uniseg"
	"os"
	"path/filepath"
	"strconv"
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

// popupDimensions reserves a border and a spare row so cat's final newline
// cannot scroll the first request off screen. Widths are terminal cells.
func popupDimensions(text string, cols, rows int) (width, height int, fits bool) {
	if cols < 4 || rows < 4 {
		return cols, rows, false
	}
	widest := 1
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if cells := uniseg.StringWidth(line); cells > widest {
			widest = cells
		}
	}
	width = min(cols, widest+3)
	needed := 1
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		// Reserve a cell at each wrap boundary for a two-cell grapheme.
		needed += uniseg.StringWidth(line)/(width-3) + 1
	}
	height = min(rows, needed+2)
	return width, height, needed+2 <= rows
}

// PopupCapacity limits a decision to items visible together. Overflow stays
// queued for separate decisions; a failed size query permits only one attempt.
func PopupCapacity(ctx context.Context, target string, requests []Request) int {
	count := min(len(requests), MaxPopupItems)
	text, err := Render(requests[:count])
	if err != nil || count == 0 {
		return count
	}
	cols, rows, err := popupTerminalSize(ctx, target)
	if err != nil {
		return 1
	}
	if _, _, fits := popupDimensions(text, cols, rows); !fits {
		return 1
	}
	return count
}

func popupTerminalSize(ctx context.Context, target string) (int, int, error) {
	// Client dimensions bound both wrapped rows and tmux's popup border.
	sizeArgs := []string{"display-message", "-p"}
	if target != "" {
		sizeArgs = append(sizeArgs, "-c", target)
	}
	sizeArgs = append(sizeArgs, "#{client_height} #{client_width}")
	sizeCtx, sizeCancel := context.WithTimeout(ctx, time.Second)
	sizeOut, sizeErr := tmux.RunCommand(sizeCtx, sizeArgs...)
	sizeCancel()
	var rows, cols int
	if sizeErr != nil {
		return 0, 0, sizeErr
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(string(sizeOut)), "%d %d", &rows, &cols); err != nil {
		return 0, 0, fmt.Errorf("permission terminal size: %w", err)
	}
	return cols, rows, nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// PopupDecision distinguishes an explicit Deny key from a dismissed request.
type PopupDecision int

const (
	PopupDismissed PopupDecision = iota
	PopupAllow
	PopupDeny
)

// OperatorDenySource marks a deliberate owner credential denial in the audit.
const OperatorDenySource = "operator deny"

func Popup(ctx context.Context, target string, requests []Request, timeout time.Duration) (bool, error) {
	decision, err := ReadPopupDecision(ctx, target, requests, timeout)
	return decision == PopupAllow, err
}

// ReadPopupDecision reads one literal operator key. On tmux 3.2a it uses a dedicated
// window: display-popup -E was observed crashing during native window creation.
func ReadPopupDecision(ctx context.Context, target string, requests []Request, timeout time.Duration) (PopupDecision, error) {
	text, err := Render(requests)
	if err != nil {
		return PopupDismissed, err
	}
	if len(requests) == 0 {
		return PopupDismissed, nil
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	cols, rows, err := popupTerminalSize(ctx, target)
	if err != nil {
		return PopupDismissed, err
	}
	width, height, fits := popupDimensions(text, cols, rows)
	if len(requests) > MaxPopupItems {
		return PopupDismissed, nil
	}
	if !fits {
		return PopupDismissed, fmt.Errorf("permission request does not fit terminal")
	}
	var lineWidths strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		fmt.Fprintf(&lineWidths, "%d ", uniseg.StringWidth(line))
	}
	dir, err := os.MkdirTemp("", "marshal-permission-")
	if err != nil {
		return PopupDismissed, err
	}
	defer os.RemoveAll(dir)
	prompt := filepath.Join(dir, "prompt")
	result := filepath.Join(dir, "decision")
	script := filepath.Join(dir, "popup")
	if err = os.WriteFile(prompt, []byte(text), 0600); err != nil {
		return PopupDismissed, err
	}
	allowKeys := "A"
	denyKeys := "D|d"
	if len(requests) == 1 && requests[0].ReadOncePath != "" {
		// Bash read -n 1 returns a successful empty input for Enter.
		allowKeys = "y|enter"
		denyKeys = "n"
	}
	// Read the full terminal sequence before treating Escape as a decision.
	body := fmt.Sprintf(`#!/bin/bash
cat %s
printf '\033[1A'
key=''
# EPOCHREALTIME is Bash's clock; use an absolute deadline even across redraws.
now=${EPOCHREALTIME/./}
deadline=$((now + %d))
expired=false
while :; do
 now=${EPOCHREALTIME/./}
 remaining=$((deadline - now))
 if (( remaining <= 0 )); then
  expired=true
  printf '\r\033[KExpired. Denied. Press any key to close.'
  # Retain input ownership until dismissal: a late A must not reach the chat.
  IFS= read -r -s -n 1 key
  break
 fi
 printf '\r\033[KF7/F8/F9/F11/F12 navigate; request stays pending · Time remaining: %%d s' "$(((remaining + 999999) / 1000000))"
 slice=$remaining
 (( slice > 1000000 )) && slice=1000000
 printf -v wait '%%d.%%06d' "$((slice / 1000000))" "$((slice %% 1000000))"
 IFS= read -r -s -n 1 -t "$wait" key
 status=$?
 now=${EPOCHREALTIME/./}
 if (( status == 0 )); then
  [[ -z $key ]] && key=enter
  if (( now >= deadline )); then
   expired=true
   # A late key can win a scheduling race with read's timeout. Show the
   # expiry result even though that key has already been consumed.
   printf '\r\033[KExpired. Denied.'
  fi
  break
 fi
 (( status <= 128 )) && break # EOF denies without waiting for dismissal.
done
printf '\n'
if [[ -n $key ]]; then
 if [[ $key == $'\e' ]]; then
  sequence=''
  while IFS= read -r -s -n 1 -t .05 part; do
   sequence+="$part"
   [[ $part == '~' || $part =~ [[:alpha:]] || ${#sequence} -ge 16 ]] && break
  done
  case "$sequence" in
   '[18~') key=F7;; '[19~') key=F8;; '[20~') key=F9;; '[23~') key=F11;; '[24~') key=F12;;
  esac
 fi
fi
[[ $expired == true ]] && key=expired
case "$key" in
 %s)
  # Recheck wrapping in the actual popup, including a resize while it was open.
  read -r actualRows actualCols < <(stty size 2>/dev/null) || { actualRows=%d; actualCols=%d; }
  needed=1
  if (( actualCols > 1 )); then
   for cells in %s; do (( needed += cells / (actualCols - 1) + 1 )); done
  fi
  if (( actualCols > 1 && needed <= actualRows )); then printf allow > %s; else printf dismiss > %s; fi;;
 %s) printf deny > %s;;
 F7|F8|F9|F11|F12) printf 'navigate:%%s' "$key" > %s;;
 *) printf dismiss > %s;;
esac
`, quote(prompt), timeout.Microseconds(), allowKeys, height-2, width-2, lineWidths.String(), quote(result), quote(result), denyKeys, quote(result), quote(result), quote(result))
	if err = os.WriteFile(script, []byte(body), 0700); err != nil {
		return PopupDismissed, err
	}
	// The script owns expiry and consumes dismissal before releasing input.
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	// Query the server, which may differ from the client executable.
	version, versionErr := tmux.RunCommand(child, "display-message", "-p", "#{version}")
	if versionErr == nil && strings.TrimSpace(string(version)) == "3.2a" {
		return windowDecision(child, target, script, result, len(requests))
	}
	args := []string{"display-popup", "-E", "-w", strconv.Itoa(width), "-h", strconv.Itoa(height)}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "/bin/bash "+quote(script))
	if _, err = tmux.RunCommand(child, args...); err != nil {
		return PopupDismissed, err
	}
	data, err := os.ReadFile(result)
	if os.IsNotExist(err) {
		return PopupDismissed, nil
	}
	return popupResult(data, len(requests), err)
}

// Create detached, then select only after tmux has finished creating the pane.
// Closing the window, EOF, or timeout all deny, just as closing a popup does.
func windowDecision(ctx context.Context, target, script, result string, count int) (PopupDecision, error) {
	args := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "marshal-permission"}
	if target != "" {
		args = append(args, "-t", target)
	}
	args = append(args, "/bin/bash", script)
	out, err := tmux.RunCommand(ctx, args...)
	if err != nil {
		return PopupDismissed, err
	}
	pane := strings.TrimSpace(string(out))
	if !strings.HasPrefix(pane, "%") {
		return PopupDismissed, fmt.Errorf("permission window has no pane identity")
	}
	defer tmux.RunCommand(context.Background(), "kill-window", "-t", pane)
	if _, err := tmux.RunCommand(ctx, "select-window", "-t", pane); err != nil {
		return PopupDismissed, err
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(result)
		if err == nil && len(data) > 0 {
			return popupResult(data, count, nil)
		}
		if err != nil && !os.IsNotExist(err) {
			return PopupDismissed, err
		}
		if _, err := tmux.RunCommand(ctx, "display-message", "-p", "-t", pane, "#{pane_id}"); err != nil {
			// The window can close after writing its decision, between the
			// first read and the pane probe.
			data, err := os.ReadFile(result)
			if os.IsNotExist(err) {
				return PopupDismissed, nil
			}
			return popupResult(data, count, err)
		}
		select {
		case <-ctx.Done():
			return PopupDismissed, nil
		case <-ticker.C:
		}
	}
}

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

// Navigation closes only the display, never the pending request.
type Navigation struct{ Key string }

func (n *Navigation) Error() string { return "permission popup navigation: " + n.Key }
func popupResult(data []byte, count int, err error) (PopupDecision, error) {
	if err != nil || count > MaxPopupItems {
		return PopupDismissed, err
	}
	result := string(data)
	switch result {
	case "allow":
		return PopupAllow, nil
	case "deny":
		return PopupDeny, nil
	}
	if key, ok := strings.CutPrefix(result, "navigate:"); ok {
		return PopupDismissed, &Navigation{Key: key}
	}
	return PopupDismissed, nil
}
