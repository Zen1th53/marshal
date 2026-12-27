package marshal

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// unhurried is an engine whose programs each take a while to end.
type unhurried struct{ engineBranch }

func (u unhurried) Close(s engines.Session) *engines.Failure {
	time.Sleep(700 * time.Millisecond)
	return u.engineBranch.Close(s)
}

func (u unhurried) Stop() { // it ends them all at once
	time.Sleep(700 * time.Millisecond)
	u.engineBranch.Stop()
}

// Marshal closes several conversations as fast as one: their engines end beside each other.
func TestClosingDoesNotWaitForEachConversation(t *testing.T) {
	alone(t)
	script := filepath.Join(t.TempDir(), "three.play")
	if err := os.WriteFile(script, []byte(threeModels), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	r := beginWith(t, unhurried{engines.New()}, t.TempDir(), t.TempDir())
	p := visit(t, r)
	for range 5 {
		f := p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && usesModel("large")(f) })
		p.say(f, "Hello")
		p.conversation(p.until("the reply", ended(1)), "new", "")
	}
	began := time.Now()
	r.close()
	if took := time.Since(began); took > 2500*time.Millisecond {
		t.Fatalf("closing five conversations took %v", took)
	}
}
