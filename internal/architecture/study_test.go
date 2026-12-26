package architecture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func studyEngine(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
	out := make(chan Event, 2)
	out <- Event{Kind: KindText, Text: `{"title":"Project","parts":[{"id":"all","name":"All","files":["/"]}]}`}
	out <- Event{Kind: KindFinished}
	close(out)
	return out, nil
}

func TestStudy(t *testing.T) {
	t.Setenv("PATH", "")
	for _, tc := range []struct {
		name        string
		files       map[string]string
		choice, why string
	}{
		{"tree", map[string]string{"main.js": "import './orders/list.js'", "orders/list.js": "", "accounts/user.js": ""}, "Keep it a tree", "2 main folders and no links"},
		{"near", map[string]string{"main.js": "import './orders/list.js'", "orders/list.js": "import '../accounts/user.js'", "accounts/user.js": ""}, "Keep the existing branches", "one link outside the tree rules in 2 main folders"},
		{"tangled", map[string]string{"src/accounts/user.js": "import '../orders/list.js'", "src/orders/list.js": "import '../accounts/user.js'", "src/mail/send.js": ""}, "Grow new features as separate branches", "accounts and orders use each other in 2 places"},
		{"flat", map[string]string{"main.js": "import './list.js'", "list.js": ""}, "Start a root and the first branches", "2 source files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := Needs{Folder: t.TempDir(), Keep: t.TempDir(), ConverseWith: studyEngine}
			for file, body := range tc.files {
				name := filepath.Join(n.Folder, file)
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			p := must(New().Open(n))
			// No read of the project is needed to offer a study.
			moved := n.Folder + "-away"
			if err := os.Rename(n.Folder, moved); err != nil {
				t.Fatal(err)
			}
			o := must(p.OfferStudy())
			if !o.Show || o.Study != "Study this project" || o.Later != "Not now" || must(p.OfferStudy()).Show || len(must(os.ReadDir(n.Keep))) != 1 {
				t.Fatal(o)
			}
			if err := p.DeferStudy(); err != nil {
				t.Fatal(err)
			}
			p.Close()
			if err := os.Rename(moved, n.Folder); err != nil {
				t.Fatal(err)
			}
			p = must(New().Open(n))
			defer p.Close()
			if o = must(p.OfferStudy()); o.Show || !o.Deferred || o.Study == "" {
				t.Fatal(o)
			}
			if r, _, err := p.FirstFeature(t.Context(), "add a cart", TreeNeeds{}); err != nil || r.Choice != "" {
				t.Fatal(r, err)
			}
			if _, err := p.TreeBaseline(); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.converseWith = func(ctx context.Context, w Worker, prompt string) (<-chan Event, func(string, string) error) {
				cancel()
				return studyEngine(ctx, w, prompt)
			}
			if last := lastOf(p.StudyWith(ctx, Worker{})); last.Kind != KindFailed || last.Text != "Stopped." {
				t.Fatal(last)
			}
			if _, err := p.LastStudy(); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			p.converseWith = studyEngine
			var last Event
			progress := 0
			for last = range p.StudyWith(t.Context(), Worker{}) {
				if last.Kind == KindProgress {
					progress++
				}
				if last.Kind == KindText {
					t.Fatal("map data reached the screen")
				}
			}
			if last.Kind != KindFinished || progress < 2 {
				t.Fatal(last, progress)
			}
			s := must(p.LastStudy())
			a := s.Proposal
			if a.Recommendation != tc.choice || !strings.Contains(a.Why(), tc.why) || a.Explain != "Why this way?" || a.Alternative != "Leave it as it is" || len(must(p.MapAt(s.Revision)).Parts) != 1 {
				t.Fatal(a)
			}
			if tc.name == "tangled" && (a.Crossings != 2 || a.Root != "src" || !slices.Equal(a.Independent, []string{"mail"})) {
				t.Fatal(a)
			}
			if _, err := p.ChooseTree(a.Explain); err == nil {
				t.Fatal("explanation adopted the proposal")
			}
			choice := a.Recommendation
			if tc.name == "flat" {
				choice = a.Alternative
			}
			policy := must(p.ChooseTree(choice))
			if choice == a.Alternative {
				if r := must(p.GrowBranch(t.Context(), "add a cart", TreeNeeds{})); r.Head != "" || r.Choice != choice {
					t.Fatal(r)
				}
			}
			again := must(New().Open(n))
			defer again.Close()
			if got := must(again.LastStudy()).Policy; got != policy || got.Choice != choice || got.CheckNewBranches != (choice == tc.choice) || got.RejectNewBreaks != (got.Instruction != "") || must(again.OfferStudy()).Show {
				t.Fatal(got)
			}
		})
	}
}
