package marshal

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/work"
)

// committing is a played engine whose worker commits by itself, with the lines that tools add.
type committing struct {
	*playedEngine
	git string
}

const signedMessage = "Add the list\n\nIt is short.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\n" +
	"Co-Authored-By: Claude Haiku 5.5 <noreply@anthropic.com>\nCo-Authored-By: Ann <ann@example.org>\n"

func (s committing) Send(ctx context.Context, session engines.Session, m engines.Message) <-chan engines.Event {
	if strings.HasPrefix(m.Text, "You do one task") {
		o := oldProject{git: s.git, folder: s.order.Folder}
		for _, args := range [][]string{{"mv", "main.go", "list.go"}, {"commit", "-q", "-m", signedMessage}} {
			cmd := exec.Command(o.git, args...)
			cmd.Dir = o.folder
			if out, err := cmd.CombinedOutput(); err != nil {
				failed := make(chan engines.Event, 1)
				failed <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: string(out)}}
				close(failed)
				return failed
			}
		}
	}
	return s.playedEngine.Send(ctx, session, m)
}

// A worker commits with lines that name its tool. After Accept on the page the user's branch
// has the commit without them, and Marshal's own merge has none either. A person stays.
func TestNoToolIsNamedInTheUsersBranch(t *testing.T) {
	o := oldProject{t: t, git: gitHere(t), folder: t.TempDir()}
	alone(t)
	e := committing{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, o.git}
	r := beginWith(t, e, o.folder, t.TempDir())
	defer r.close()
	repository(t, o.git, o.folder)
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Make the list", "engine": "claude"})
	var run work.Run
	soonTrue(t, "the finished work", func() bool {
		all, _ := r.work.Runs()
		if len(all) != 1 || all[0].State == work.Running || len(r.work.Jobs()) > 0 {
			return false
		}
		run = all[0]
		return true
	})
	if run.State != work.RunFinished {
		t.Fatalf("not finished: %+v", run)
	}
	p.showsEnded(run.ID)
	p.do("work", "accept", map[string]any{"id": run.ID, "decision": p.version(run.ID)})
	log := o.says("log", "--format=%an %ae %cn %ce%n%B", "main")
	for _, word := range []string{"claude", "anthropic", "generated with", "🤖"} {
		if strings.Contains(strings.ToLower(log), word) {
			t.Errorf("%q is in the user's branch:\n%s", word, log)
		}
	}
	for _, part := range []string{"Add the list\n\nIt is short.", "Co-Authored-By: Ann <ann@example.org>"} {
		if !strings.Contains(log, part) {
			t.Errorf("%q is gone:\n%s", part, log)
		}
	}
	if merges := strings.Fields(o.says("rev-list", "--merges", "main")); len(merges) != 1 {
		t.Errorf("not the one merge of Marshal: %q", merges)
	}
}
