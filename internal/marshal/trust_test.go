package marshal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
)

func TestTrustStaysAtTheFolder(t *testing.T) {
	alone(t)
	state, parent := t.TempDir(), realDir(t)
	first := filepath.Join(parent, "shop")
	if err := os.Mkdir(first, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(first)
	h := project.New()
	h.KeepIn(state)
	saved, err := h.Open(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Put(project.Record{Kind: "turn", Key: "one", Bytes: []byte("saved")}); err != nil {
		t.Fatal(err)
	}
	var asked []string
	p := program{state: state, heads: newHeads, ask: func(_ context.Context, r *root, _ bool) (bool, error) {
		asked = append(asked, r.opened.Folder)
		return true, nil
	}, show: func(context.Context, *root, bool) error { return nil }}
	run := func() {
		t.Helper()
		if err := p.run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(asked) != 0 {
		t.Fatal("asked about saved work")
	}
	second := filepath.Join(parent, "moved")
	if err := os.Rename(first, second); err != nil {
		t.Fatal(err)
	}
	t.Chdir(second)
	run()
	run()
	if len(asked) != 1 || asked[0] != second {
		t.Fatalf("asked about %v", asked)
	}
}

// realDir is a temporary folder by its real path, as Marshal names a folder. On macOS the
// temporary folders are behind a link.
func realDir(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func trustForTest(context.Context, *root, bool) (bool, error) { return true, nil }

// An archive can include the old .marshal folder. Only the user's own saved
// session can show that this was a folder they used with 1.x.
func TestEarlierFolderTrust(t *testing.T) {
	alone(t)
	state, folder := t.TempDir(), realDir(t)
	t.Chdir(folder)
	o := oldProject{t: t, folder: folder}
	o.write(o.state("marshal-chat-tail.json"), `{"messages":[{"role":"owner","text":"Tidy the shop"}]}`)
	asked, opened := 0, 0
	p := program{state: state, heads: newHeads, ask: func(context.Context, *root, bool) (bool, error) { asked++; return false, nil }, show: func(context.Context, *root, bool) error { opened++; return nil }}
	run := func() {
		if err := p.run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	run()
	if asked != 2 || opened != 0 {
		t.Fatal("a folder supplied its own trust")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	o.write(filepath.Join(home, "sessions", "day", "one.jsonl"), fmt.Sprintf(`{"type":"session_meta","payload":{"id":"one","cwd":%q}}
{"type":"event_msg","payload":{"type":"user_message","message":"Tidy the shop"}}
`, o.state("marshal")))
	run()
	if asked != 2 || opened != 1 {
		t.Fatal("asked about an earlier saved conversation")
	}
}

type startLines chan string

func (s startLines) Write(b []byte) (int, error) { s <- string(b); return len(b), nil }

func TestPageAsksOnSwitch(t *testing.T) {
	alone(t)
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	state, first, second := t.TempDir(), realDir(t), realDir(t)
	t.Chdir(first)
	known := project.New()
	known.KeepIn(state)
	other, err := known.Open(second)
	if err != nil {
		t.Fatal(err)
	}
	lines := make(startLines, 8)
	starts := make(chan *root, 4)
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan error, 1)
	p := program{state: state, confirmed: first, ask: askTrust(0, lines), heads: func() *heads {
		h := newHeads()
		h.engines = &playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}
		return h
	}, show: func(ctx context.Context, r *root, _ bool) error { starts <- r; <-ctx.Done(); return nil }}
	go func() { over <- p.run(ctx) }()
	defer func() {
		stop()
		if err := <-over; err != nil {
			t.Error(err)
		}
	}()
	r := next(t, starts)
	tab, _ := startPage(t, r)
	for _, yes := range []bool{false, true} {
		if !strings.Contains(tab.get("/api/places/install?what=folders"), other.Folder) {
			t.Fatal("missing folder")
		}
		tab.do("install", "folder", map[string]any{"id": other.Folder})
		next(t, lines)
		key, _ := tab.key.(string)
		link := (&page{t: t, base: tab.base, bearer: key}).post("/api/again", nil).Link
		question := visitLink(t, tab.base+link)
		if !strings.Contains(question.get("/api/board"), other.Folder) {
			t.Fatal("wrong question")
		}
		if reply := question.ask("/api/conversation", map[string]any{}); reply["status"] != "refused" {
			t.Fatal("conversation available")
		}
		question.ask("/api/do", map[string]any{"trust": yes})
		r = next(t, starts)
		if yes && r.opened.Folder != other.Folder || !yes && r.opened.Folder != first {
			t.Fatal("wrong folder after the answer")
		}
		tab, _ = question.again()
	}
}

func TestLinkCannotMoveTrust(t *testing.T) {
	alone(t)
	h := project.New()
	h.KeepIn(t.TempDir())
	first, second, link := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "shop")
	if err := os.Symlink(first, link); err != nil {
		t.Skip(err)
	}
	asked := 0
	open := func(path string) {
		p, err := h.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		yes, err := h.Admit(p, func() (bool, error) { asked++; return true, nil })
		if !yes || err != nil {
			t.Fatal(err)
		}
	}
	open(link)
	open(first)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	open(link)
	if asked != 2 {
		t.Fatal("wrong number of questions", asked)
	}
}
