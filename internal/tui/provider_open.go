package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/project"
)

// What /claude, /codex, /opencode and /agy do with the words after them. Words
// that open a conversation open one that Marshal draws. The provider's own
// programs, such as its tool servers and its sign-in, run in this terminal and
// the Board comes back when they end.

type newConversationKey struct{}

// askForNew notes that the owner wrote the word new, as in /codex new. Marshal's
// other words for the same command come back to the conversation that is open.
func askForNew(ctx context.Context, word string) context.Context {
	return context.WithValue(ctx, newConversationKey{}, strings.EqualFold(word, "new"))
}

func asksForNew(ctx context.Context) bool {
	asked, _ := ctx.Value(newConversationKey{}).(bool)
	return asked
}

var providerLastWords = []string{"--continue", "--last"}

// providerOpening reads the provider's own launch options as what the owner
// wants. other is the first word that a conversation in Marshal cannot take.
func providerOpening(provider string, args []string) (want handOpen, resume string, last bool, other string) {
	value := func(i *int, name string) (string, bool) {
		if v, ok := strings.CutPrefix(args[*i], name+"="); ok {
			return v, true
		}
		if args[*i] == name && *i+1 < len(args) {
			*i++
			return args[*i], true
		}
		return "", false
	}
	one := func(i *int, names ...string) (string, bool) {
		for _, name := range names {
			if v, ok := value(i, name); ok {
				return v, true
			}
		}
		return "", false
	}
	sessions := map[string][]string{"claude": {"--resume", "-r"}, "opencode": {"--session", "-s"}, "agy": {"--conversation"}}[provider]
	texts := map[string][]string{"opencode": {"--prompt"}, "agy": {"--prompt-interactive", "-i"}}[provider]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			want.text = strings.Join(args[i+1:], " ")
			return
		}
		if provider == "codex" && i == 0 && (arg == "resume" || arg == "fork") {
			want.copy = arg == "fork"
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				resume = args[i]
			} else if i+1 >= len(args) {
				last = true
			}
			continue
		}
		if provider == "opencode" && i == 0 && arg == "run" {
			want.text = strings.Join(args[1:], " ")
			return
		}
		if slices.Contains(providerLastWords, arg) || arg == "-c" && provider != "codex" {
			last = true
			continue
		}
		if arg == "--fork" || arg == "--fork-session" {
			want.copy = true
			continue
		}
		if v, ok := one(&i, "--add-dir"); ok {
			want.folders = append(want.folders, v)
			continue
		}
		if v, ok := one(&i, "--model", "-m"); ok {
			want.model = v
			continue
		}
		if provider == "codex" {
			if setting, taken := codexOpening(args[i:]); setting != "" {
				want.settings = append(want.settings, setting)
				i += taken - 1
				continue
			}
		}
		if v, ok := one(&i, sessions...); ok {
			resume = v
			continue
		}
		if v, ok := one(&i, texts...); ok {
			want.text = v
			continue
		}
		if strings.HasPrefix(arg, "-") {
			other = arg
			return
		}
		want.text = strings.Join(args[i:], " ")
		return
	}
	return
}

// codexOpening reads a launch option of Codex that /search, /codex sandbox or
// /codex approval uses, and says how many words it takes.
func codexOpening(args []string) (setting string, taken int) {
	if args[0] == "--search" {
		return "search=on", 1
	}
	if len(args) < 2 {
		return "", 0
	}
	switch name, value := args[0], args[1]; {
	case name == "-c" && value == `web_search="disabled"`:
		return "search=off", 2
	case (name == "--sandbox" || name == "-s") && oneOf(value, "read-only", "workspace-write"):
		return "sandbox=" + value, 2
	case (name == "--ask-for-approval" || name == "-a") && oneOf(value, "on-request", "never"):
		return "approval=" + value, 2
	}
	return "", 0
}

// openProviderCommand carries out a provider command of the owner. args are the
// provider's own words.
func (w *Workspace) openProviderCommand(ctx context.Context, provider string, args []string) (answer string, err error) {
	defer func() { err = inItsOwnWords(ctx, err) }()
	provider = canonicalNeutralProvider(provider)
	args = app.NormalizeProviderArgs(provider, args)
	operation := app.ProviderArgOperation(provider, args)
	program := len(args) > 0 && !strings.HasPrefix(args[0], "-") && operation != "cli" && operation != "new" &&
		!(provider == "codex" && (operation == "resume" || operation == "fork")) && !(provider == "opencode" && operation == "run")
	if hasHelpFlag(args) && oneOf(strings.ToLower(args[0]), "cli", "interactive", "chat", "open", "tui", "new") {
		args = args[1:] // Marshal's own word, unknown to the provider
	}
	if program || hasHelpFlag(args) {
		return w.runProviderProgram(ctx, provider, args)
	}
	if err := app.ObserveProviderDialect(ctx, provider).Check(operation, true); err != nil {
		return "", err
	}
	want, resume, last, other := providerOpening(provider, args)
	want.fresh = asksForNew(ctx)
	return w.openWanted(ctx, provider, want, resume, last, other)
}

// openWanted opens what the owner's words said: a new conversation, the one that
// resume names, or the last one.
func (w *Workspace) openWanted(ctx context.Context, provider string, want handOpen, resume string, last bool, other string) (answer string, err error) {
	defer func() { err = inItsOwnWords(ctx, err) }()
	provider = canonicalNeutralProvider(provider)
	name := providerDisplayName(provider)
	if other != "" {
		return "", fmt.Errorf("Nothing was opened: %s is not an option of a conversation in Marshal. /%s new takes --add-dir <folder> and --model <name>; /model, /effort and /mode change the rest inside the conversation", other, provider)
	}
	for i, folder := range want.folders {
		full, err := w.handFolder(folder)
		if err != nil {
			return "", err
		}
		want.folders[i] = full
	}
	switch {
	case resume != "":
		auth := (&CommandHandler{ws: w}).sessionAuthority()
		if auth == nil {
			return "", errors.New("no project is open here, so no earlier conversation can be found")
		}
		named := provider
		if named == "agy" {
			named = "antigravity"
		}
		c, err := auth.ResolveNativeConversation(ctx, named, resume)
		if err != nil {
			return "", err
		}
		want.from = app.EarlierConversationID(c)
	case last:
		from, err := w.lastOwnConversation(ctx, provider)
		if err != nil {
			return "", err
		}
		want.from = from
	case want.copy:
		return "", fmt.Errorf("Nothing was opened: name the conversation to copy; /%s sessions lists them", provider)
	}
	out, err := w.openHandSession(ctx, provider, want)
	if err != nil && resume != "" {
		return "", fmt.Errorf("%s did not go on with this conversation: %w", name, err)
	}
	return out, err
}

// runProviderProgram runs one of the provider's own programs in this terminal.
// Its help is only text and is shown as an answer.
func (w *Workspace) runProviderProgram(ctx context.Context, provider string, args []string) (string, error) {
	name := providerDisplayName(provider)
	binary, err := project.FindBinary(provider)
	if err != nil {
		return "", fmt.Errorf("%w; Install %s and make %s available on PATH, then retry", err, name, provider)
	}
	if err := app.ObserveProviderDialect(ctx, provider).Check(app.ProviderArgOperation(provider, args), true); err != nil {
		return "", err
	}
	args, refusal, help := checkNativePassthroughSafety(provider, args)
	if refusal != "" {
		return refusal, nil
	}
	if help {
		return w.runOneShotHelp(ctx, provider, binary, args)
	}
	if w.terminal == nil || !w.terminal.IsTerminal() || commandSourceOf(ctx) == commandSourceWeb {
		return "", fmt.Errorf("native %s requires an interactive terminal; type /%s %s in Marshal's terminal", name, provider, args[0])
	}
	in, out := app.HostSignIn(provider)
	argv := append([]string{provider}, args...)
	same := func(own []string) bool {
		return len(own) > 0 && slices.Equal(app.NormalizeProviderArgs(provider, own[1:]), args)
	}
	switch {
	case same(in):
		return w.signInHere(ctx, provider)
	case same(out):
		return w.signOutHere(ctx, provider, argv)
	}
	env, err := w.signInEnv(ctx, provider)
	if err != nil {
		return "", err
	}
	finished, err := w.runInThisTerminal(ctx, argv, env, w.providerRoot(), name+"'s own program: "+strings.Join(argv, " ")+" · the Board comes back when it ends")
	if err != nil {
		return "", err
	}
	if !finished {
		return "", fmt.Errorf("%s was stopped", strings.Join(argv, " "))
	}
	return strings.Join(argv, " ") + " has ended.", nil
}

// signOutHere runs the provider's own sign-out, which the owner has confirmed.
func (w *Workspace) signOutHere(ctx context.Context, provider string, argv []string) (string, error) {
	name := providerDisplayName(provider)
	env, err := w.signInEnv(ctx, provider)
	if err != nil {
		return "", err
	}
	finished, err := w.runInThisTerminal(ctx, argv, env, w.providerRoot(), name+"'s own sign-out: "+strings.Join(argv, " "))
	ClearAuthPreflightObservations()
	w.requestRepaint()
	if err != nil {
		return "", err
	}
	if !finished {
		return "", fmt.Errorf("the sign-out of %s was stopped; it is not known whether it is signed out", name)
	}
	return fmt.Sprintf("%s's sign-out has ended. Every program on this computer that uses this account is signed out with it. /%s login signs in again.", name, provider), nil
}
