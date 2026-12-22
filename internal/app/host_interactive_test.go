package app

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestSignInHandover(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	for _, provider := range []string{"claude", "codex", "agy", "opencode"} {
		reply, err := h.operation("", control.BeginSignIn{Client: "one", Provider: control.Ref(provider)})
		if err != nil || reply.SignIn == nil || string(reply.SignIn.Program) != SignInProgram(provider)[0] {
			t.Fatalf("%s: %+v, %v", provider, reply.SignIn, err)
		}
		// The terminal that asked has the only open sign-in.
		if _, err := h.operation("", control.BeginSignIn{Client: "two", Provider: control.Ref(provider)}); !errors.Is(err, model.ErrConflict) {
			t.Fatalf("%s: a second terminal got %v", provider, err)
		}
		if _, err := h.operation("", control.EndSignIn{Client: "two", Handover: reply.SignIn.ID, Finished: true}); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("%s: another terminal ended it: %v", provider, err)
		}
		if _, err := h.operation("", control.EndSignIn{Client: "one", Handover: reply.SignIn.ID, Finished: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.operation("", control.BeginSignIn{Client: "two", Provider: control.Ref(provider)}); err != nil {
			t.Fatalf("%s: after the end: %v", provider, err)
		}
	}
	if _, err := h.operation("", control.BeginSignIn{Client: "one", Provider: "sudo"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("a program outside the table: %v", err)
	}
}
