package marshal

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
)

type missingCodex struct {
	*playedEngine
	presses atomic.Int32
}

func (e *missingCodex) Engines() []engines.Engine {
	all := e.playedEngine.Engines()
	all[0].Button = &engines.Button{Label: "Install Codex", Page: "https://example.org/codex"}
	all[0].Install = func(context.Context, func(string)) error {
		e.presses.Add(1)
		return errors.New("Could not install Codex. Try again.")
	}
	return all
}

func TestMissingEngineInstall(t *testing.T) {
	alone(t)
	e := &missingCodex{playedEngine: &playedEngine{Head: engines.New()}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("the missing engine", rawHas("Install Codex"))
	if !rawHas(`"canInstall":true`)(f) || e.presses.Load() != 0 {
		t.Fatal("expected an available, unpressed Install button")
	}
	p.do("team", "install", map[string]any{"engine": "codex"})
	p.until("the installer result", rawHas("Could not install Codex. Try again."))
	if got := e.presses.Load(); got != 1 {
		t.Fatalf("one press called the installer %d times", got)
	}
}
