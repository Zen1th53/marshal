package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// `marshal <provider> login` signs in without the Board: the provider's own
// program runs in this terminal, for the account the project's Marshal uses,
// and a running host then checks for itself. Marshal reads nothing of it.

// signInArgs reports whether args only ask for the provider's sign-in. With
// further options they go to the provider as before.
func signInArgs(provider string, args []string) bool {
	program := app.SignInProgram(provider)
	return len(program) > 0 && (slices.Equal(args, []string{"login"}) || len(program) > 1 && slices.Equal(args, program[1:]))
}

func (c *command) signIn(ctx context.Context, provider string) int {
	answer, err := c.signInHere(ctx, providerspec.Canonical(provider))
	if err != nil {
		fmt.Fprintln(c.stderr, err)
		return exitCode(err)
	}
	fmt.Fprintln(c.stdout, answer)
	return 0
}

func (c *command) signInHere(ctx context.Context, provider string) (string, error) {
	if !c.isInteractiveTerminal() {
		return "", errors.New("signing in needs an interactive terminal")
	}
	argv := app.SignInProgram(provider)
	if _, err := project.FindBinary(argv[0]); err != nil {
		return "", err
	}
	host, window, err := c.beginSignIn(ctx, provider)
	if err != nil {
		return "", err
	}
	if host == nil {
		app.UseSavedCodexHome()
	}
	env := tui.SignInEnvironment()
	fmt.Fprintf(c.stderr, "%s's own program follows. Leave it when you are signed in.\n", provider)
	finished, runErr := tui.RunTerminalProgram(ctx, argv, env, c.canonicalRoot(ctx))
	if finished && len(argv) == 1 {
		runErr = nil // how it ended says nothing about the sign-in
	}
	if host != nil {
		host.end(ctx, c, finished && runErr == nil)
	}
	answer, err := tui.CheckSignIn(context.WithoutCancel(ctx), provider, env, runErr)
	if err == nil && window {
		answer += " A Marshal window that is open now can take a quarter of an hour to notice; until then it may still say that " + provider + " is not signed in."
	}
	return answer, err
}

// hostSignIn is a sign-in that a running host knows of.
type hostSignIn struct {
	client  *api.Client
	project string
	op      control.EndSignIn
}

// beginSignIn tells the project's host, if one runs, and takes over its Codex
// account. A folder without a project or a host is no reason not to sign in.
// window reports a Marshal window that has no host to tell: it answers only for
// its Board, and uses the saved Codex account too.
func (c *command) beginSignIn(ctx context.Context, provider string) (host *hostSignIn, window bool, err error) {
	layout, err := project.Discover(c.root)
	if err != nil {
		return nil, false, nil
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return nil, false, nil
	}
	ask, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	version, err := client.OperatorVersion(ask)
	if errors.Is(err, api.ErrRuntimeNotRunning) || err == nil && version.ProjectID == "" {
		return nil, false, nil
	}
	if err == nil && version.Version == api.OperatorBoardOnlyVersion {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	// The same rule as on the Board. Of Codex the host names its account.
	if state, err := client.OfferProviderHomes(ask, workerenv.ReadProviderHomes(os.Getenv)); err == nil {
		for _, change := range state.Changes {
			if change.Name != "CODEX_HOME" {
				return nil, false, fmt.Errorf("this terminal uses another %s than the running Marshal, so the sign-in would be for another account; sign in from the terminal that started it", change.Name)
			}
		}
	}
	if provider == "codex" {
		account, err := client.OperatorCodexAccount(ask, "")
		if err != nil {
			return nil, false, fmt.Errorf("the running Marshal did not say which Codex account it uses: %w", err)
		}
		if err := os.Setenv("CODEX_HOME", account.Home); err != nil {
			return nil, false, err
		}
	}
	h := &hostSignIn{client: client, project: version.ProjectID, op: control.EndSignIn{Client: control.Ref(uuid.NewString())}}
	reply, err := client.SessionOperation(ask, control.SessionCommand{RequestID: uuid.NewString(), ProjectID: h.project,
		Operation: control.BeginSignIn{Client: h.op.Client, Provider: control.Ref(provider)}})
	if err != nil {
		return nil, false, err
	}
	if reply.SignIn == nil {
		return nil, false, errors.New("the running Marshal did not open the sign-in; try again")
	}
	h.op.Handover = reply.SignIn.ID
	return h, false, nil
}

func (h *hostSignIn) end(ctx context.Context, c *command, ran bool) {
	h.op.Finished = ran
	// The host keeps the sign-in open until it is told, so this is sent also
	// when the command is being stopped.
	ask, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := h.client.SessionOperation(ask, control.SessionCommand{RequestID: uuid.NewString(), ProjectID: h.project, Operation: h.op}); err != nil {
		fmt.Fprintln(c.stderr, "The running Marshal could not check the sign-in now; it does when the provider is used next.")
	}
}
