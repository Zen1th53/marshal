package tui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// The keys of the Board v2 readiness screen's own cards, and the key bar of
// the v2 cards. Every key the v2 Board draws acts as labelled in the state
// it is drawn in:
//
//   - the Usage counts card: y keeps telemetry on and records that the
//     owner was told (the one-time notice, cloud.Store.TakeTelemetryNotice);
//     t turns it off through cloud.SetTelemetry, the call `marshal
//     telemetry disable` makes; ? says what is sent. After y or t the card
//     goes.
//   - g, offered when an installed provider is not signed in and the Board
//     has a real terminal: the provider's own sign-in program runs in this
//     terminal in place of the Board; when it ends the Board is back and the
//     provider is checked again. Nothing is sent again by itself.
//   - a decision or paused card's key bar is the card's own buttons, esc for
//     "later" on a decision, and the palette and help when they can run.

// v2ReadyShown is what the last v2 paint drew on the readiness screen.
type v2ReadyShown struct {
	mu     sync.Mutex
	usage  bool // the Usage counts card
	signIn bool // the g sign in button
	// offered is the provider g signs in to now, "" for none.
	offered string
	// signedOut are all providers of the checklist that have a sign-in
	// program and are not signed in; the Web Board names the command.
	signedOut []string
	// signingIn is the provider whose sign-in program has this terminal.
	signingIn string
	// tried is the provider whose sign-in program ran last.
	tried string
}

var v2Ready sync.Map // *Workspace -> *v2ReadyShown

func (w *Workspace) v2ReadyState() *v2ReadyShown {
	if s, ok := v2Ready.Load(w); ok {
		return s.(*v2ReadyShown)
	}
	s, _ := v2Ready.LoadOrStore(w, &v2ReadyShown{})
	return s.(*v2ReadyShown)
}

// noteV2Ready records which readiness keys the paint drew.
func (w *Workspace) noteV2Ready(usage, signIn bool) {
	s := w.v2ReadyState()
	s.mu.Lock()
	s.usage, s.signIn = usage, signIn
	s.mu.Unlock()
}

// v2TelemetryWhat is what ? on the Usage counts card says.
const v2TelemetryWhat = "Usage counts send a random installation ID and public key, the Marshal version, OS and architecture, the run mode, and start and heartbeat times; no code, prompts or file names. docs/telemetry.md lists every field. y keeps it on, t turns it off (as marshal telemetry disable does)."

// v2TelemetryParts are the telemetry choice's effects; tests replace them.
var v2TelemetryParts = struct {
	keep    func(ctx context.Context, root string) error
	disable func(ctx context.Context, root string) error
}{
	keep: func(ctx context.Context, root string) error {
		dir, err := cloud.MachineStateDir(filepath.Join(root, projectid.StateDirName))
		if err != nil {
			return err
		}
		cloud.NewStore(dir).TakeTelemetryNotice(ctx)
		return nil
	},
	disable: func(ctx context.Context, root string) error {
		dir, err := cloud.MachineStateDir(filepath.Join(root, projectid.StateDirName))
		if err != nil {
			return err
		}
		_, _, err = cloud.SetTelemetry(ctx, dir, false, BuildVersion)
		return err
	},
}

// addV2ReadyActions puts g on the readiness checklist's action row when a
// provider is installed but not signed in and this Board has a terminal to
// lend; elsewhere the row's plain hint says how to sign in.
func (w *Workspace) addV2ReadyActions(r *vm.Readiness) {
	var all []string
	var rows []int
	for i, c := range r.Checks {
		name := checkProvider(c)
		if name == "" || !strings.Contains(c.Text, "not signed in") || app.SignInProgram(name) == nil || slices.Contains(all, name) {
			continue
		}
		all, rows = append(all, name), append(rows, i)
	}
	shown := w.v2ReadyState()
	shown.mu.Lock()
	provider, at := "", -1
	if len(all) > 0 && w.terminal != nil && w.terminal.IsTerminal() && w.uiEvents != nil {
		// The one after the last tried, so that a provider the owner has no
		// account for does not keep the others from the key.
		next := (slices.Index(all, shown.tried) + 1) % len(all)
		provider, at = all[next], rows[next]
	}
	shown.offered, shown.signedOut = provider, all
	shown.mu.Unlock()
	if provider == "" {
		return
	}
	r.Checks[at].Hint = signInHint(provider) + " · g opens it here"
	r.Actions = append(r.Actions, vm.Key{Key: "g", Label: "sign in to " + provider})
}

// chooseTelemetry keeps telemetry on (and records the notice shown) or turns
// it off. The card goes at once; the choice is saved off the input loop.
func (w *Workspace) chooseTelemetry(ctx context.Context, keep bool) {
	w.markTelemetryChoice(keep)
	run := func(ctx context.Context) {
		err := w.saveTelemetryChoice(ctx, keep)
		switch {
		case err != nil:
			w.memoryAnswer("Could not save the usage counts choice: "+err.Error(), true)
		case keep:
			w.RecordActivity("Usage counts stay on: anonymous install and version counts only. marshal telemetry disable turns them off.")
			w.memoryAnswer("Usage counts stay on.", false)
		default:
			w.RecordActivity("Usage counts turned off, as marshal telemetry disable does.")
			w.memoryAnswer("Usage counts are off.", false)
		}
		w.requestRepaint()
	}
	if !w.startBackground(ctx, run) {
		run(ctx)
	}
}

// markTelemetryChoice takes the Usage counts card away at once.
func (w *Workspace) markTelemetryChoice(keep bool) {
	s := &w.v2m
	s.mu.Lock()
	s.probe.Told = true
	if !keep {
		s.probe.TelemetryOn = false
	}
	s.mu.Unlock()
	w.noteV2Ready(false, false)
}

// saveTelemetryChoice records the choice; when it cannot be saved the saved
// choice is read again.
func (w *Workspace) saveTelemetryChoice(ctx context.Context, keep bool) error {
	root := w.providerRoot()
	var err error
	if keep {
		err = v2TelemetryParts.keep(ctx, root)
	} else {
		err = v2TelemetryParts.disable(ctx, root)
	}
	if err != nil {
		w.v2m.mu.Lock()
		w.v2m.at = time.Time{}
		w.v2m.mu.Unlock()
	}
	return err
}

// openSignIn is g: the sign-in program of the provider the key was offered for
// takes this terminal until it ends.
func (w *Workspace) openSignIn() {
	s := w.v2ReadyState()
	s.mu.Lock()
	provider, busy := s.offered, s.signingIn != ""
	if provider != "" && !busy {
		s.signingIn = provider
	}
	s.mu.Unlock()
	if provider == "" || busy {
		return
	}
	done := func() {
		s.mu.Lock()
		s.signingIn, s.tried = "", provider
		s.mu.Unlock()
	}
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		defer done()
		answer, err := w.signInHere(ctx, provider)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			answer = err.Error()
		}
		w.publishAnswerHere(answer, err != nil)
		w.requestRepaint()
		if w.pickerOpen() {
			// The launch screen waits for a provider that can plan.
			w.closePicker()
			w.retryLaunchCheck()
		}
	}) {
		done()
	}
}
