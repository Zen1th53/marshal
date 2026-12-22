package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// Signing in happens in the owner's own terminal: the host names the provider's
// own program, the terminal that asked runs it, and the host then looks for
// itself. Nothing that is typed or shown there reaches the host.

// signInHandoverFor is how long a sign-in keeps others out. A terminal that was
// closed meanwhile never says that it is done.
const signInHandoverFor = 15 * time.Minute

type signInHandover struct {
	id, client control.Ref
	began      time.Time
}

// signInHandovers are the open ones, at most one for each provider.
type signInHandovers struct {
	mu   sync.Mutex
	open map[string]signInHandover
}

var hostSignIns sync.Map // *ExecutionHost to *signInHandovers

func signInsOf(h *ExecutionHost) *signInHandovers {
	s, _ := hostSignIns.LoadOrStore(h, &signInHandovers{open: map[string]signInHandover{}})
	return s.(*signInHandovers)
}

// SignInProgram is the provider's own program for signing in, run without a
// shell. It comes from Marshal's table and never from the provider. nil means
// that there is none.
func SignInProgram(provider string) []string {
	if providerspec.Canonical(provider) == "agy" {
		// It has no command for it: its first screen signs in.
		return []string{"agy"}
	}
	in, _ := HostSignIn(provider)
	return in
}

// UseSavedCodexHome puts the owner's saved Codex account in use in a process
// that opens no project, as opening one does.
func UseSavedCodexHome() { applySavedCodexHome() }

// SignInRan notes that the provider's sign-in program ran in the owner's
// terminal and checks again. That it ended says nothing about the sign-in, so
// until the check answers the state is unknown.
func (r *Runtime) SignInRan(provider string) {
	r.signalProviderCheck(providerspec.Canonical(provider), AuthStatusUnknown, "Sign-in program ended")
	r.workerQuotaFinished(provider) // the limits of the account that is signed in now
}

func (s *signInHandovers) begin(provider string, client, id control.Ref, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, held := s.open[provider]; held && old.client != client && now.Sub(old.began) < signInHandoverFor {
		return fmt.Errorf("%w: a sign-in to %s is already open in another terminal", model.ErrConflict, provider)
	}
	s.open[provider] = signInHandover{id: id, client: client, began: now}
	return nil
}

func (s *signInHandovers) end(client, id control.Ref) (provider string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for provider, held := range s.open {
		if held.id == id && held.client == client {
			delete(s.open, provider)
			return provider, true
		}
	}
	return "", false
}

func init() {
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, c control.SessionCommand, op control.BeginSignIn) (control.SessionReply, error) {
		provider := providerspec.Canonical(string(op.Provider))
		argv := SignInProgram(provider)
		if len(argv) == 0 {
			return control.SessionReply{}, fmt.Errorf("%w: Marshal knows no sign-in program for this provider", model.ErrNotFound)
		}
		id := control.Ref(c.RequestID)
		if err := signInsOf(h).begin(provider, op.Client, id, time.Now()); err != nil {
			return control.SessionReply{}, err
		}
		reply := control.SignInHandover{ID: id, Program: control.Ref(argv[0]), Arguments: []control.Ref{}}
		for _, arg := range argv[1:] {
			reply.Arguments = append(reply.Arguments, control.Ref(arg))
		}
		return control.SessionReply{SignIn: &reply}, nil
	})
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, _ control.SessionCommand, op control.EndSignIn) (control.SessionReply, error) {
		provider, ok := signInsOf(h).end(op.Client, op.Handover)
		if !ok {
			return control.SessionReply{}, fmt.Errorf("%w: this sign-in is not open any more", model.ErrNotFound)
		}
		if op.Finished {
			h.runtime.SignInRan(provider)
		} else {
			// It may have signed in or out before it was stopped.
			h.runtime.RecheckProviderSignIn(provider)
		}
		return control.SessionReply{}, nil
	})
}
