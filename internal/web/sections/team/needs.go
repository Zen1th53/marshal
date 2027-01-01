package team

import (
	"context"
	"time"
)

// Needs is what the Team page needs from outside. Each may be nil: then that part
// is not offered. The contexts end with the window.
type Needs struct {
	// Engines looks at every engine that Marshal can work with, also at those that
	// are not on this computer. It is asked when the window opens and after a
	// sign-in, so it may take seconds but must not start work.
	Engines func(ctx context.Context) ([]Engine, error)
	// Changed tells when something else than this window has changed how an engine stands
	// or what an account has left: a sign-in in the terminal, or a reply that ended there.
	// It must not tell of what this window asks for. Nil: the page hears that with the
	// next reply, sign-in or change of a setting.
	Changed func(ctx context.Context) <-chan struct{}
	// Check looks at one engine again, for a press.
	Check func(ctx context.Context, engine string) (Engine, error)
	// SignIn carries out one of the Ways of an engine and returns when the user is
	// signed in, or with why not. The end of ctx gives it up.
	SignIn func(ctx context.Context, engine, way string) error
	// SignInTo is SignIn for one account, from a reply that failed for want of it; an
	// empty account is the engine's usual one. Nil: such a reply only has its Button.
	SignInTo func(ctx context.Context, engine, account string) error
	// Skills are what the engines can load by themselves in this project. It reads
	// the disk and is asked only for a press.
	Skills func() []Skill
}

// Skill is one that an engine finds. Marshal only shows it.
type Skill struct {
	Name   string `json:"name"`
	About  string `json:"about"`
	Engine string `json:"engine"` // the ID of the engine that loads it
	Whose  string `json:"whose"`  // "user", "project" or "plug-in"
	Plugin string `json:"plugin"` // the name of the plug-in; may be empty
}

// Known is an answer that may be missing.
type Known int

// The answers.
const (
	Unknown Known = iota
	Yes
	No
)

// Engine is how one engine stands on this computer.
type Engine struct {
	// Install is the press offered for a missing engine. Progress ends on return.
	Install func(ctx context.Context, say func(string)) error `json:"-"`

	ID        string // "claude", "codex", "antigravity" (also as "agy")
	Installed Known
	SignedIn  Known
	Version   string    // of its program
	Adapter   string    // the version of what connects it to Marshal
	Account   string    // half hidden, like "abc…@example.org"; may be empty
	Checked   time.Time // when this was found out; zero is now
	Why       string    // one sentence when it cannot be used
	Ways      []Way     // to sign in, by its own words
	Button    Button    // opens a page that helps when nothing else does
}

// Way is one way to sign in to an engine.
type Way struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	About string `json:"about"`
}

// Button opens a web address. Without a Title it is not shown.
type Button struct {
	Title   string `json:"title"`
	Address string `json:"address"`
}
