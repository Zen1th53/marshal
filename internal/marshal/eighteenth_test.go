package marshal

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// What the runs with a real engine and on a Mac found, seen through what the windows ask.

// The temporary folders of the tests are made in one of their own, because a start of Marshal
// clears what a killed one left there. Its path is short, as that of a socket has to be.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("/tmp", "mr-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", folder)
	code := m.Run()
	os.RemoveAll(folder)
	os.Exit(code)
}

// The terminal names the engine that is open at once, and another of its models can be chosen
// while the lists are still being read. The engine is set to it before the message.
func TestFirstModelInTheTerminal(t *testing.T) {
	r, e := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs, began := r.needsOfTerminal(nil), time.Now()
	named := time.Duration(0)
	for {
		all, _, err := needs.Engines(t.Context())
		if err != nil || len(all) != 1 || !all[0].Coming {
			t.Fatalf("after %v: %+v %v", time.Since(began), all, err)
		}
		if named == 0 {
			if named = time.Since(began); named > time.Second || all[0].Name != "Played" {
				t.Errorf("the engine was named after %v: %+v", named, all[0])
			}
		}
		if slices.ContainsFunc(all[0].Models, func(m terminal.Model) bool { return m.Name == "Played Small" }) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	took := time.Since(began)
	t.Logf("the engine was named after %v, and its models after %v", named, took)
	if took > playedStart+time.Second {
		t.Errorf("no model could be chosen before %v", took)
	}
	needs.GetReady(t.Context(), terminal.Next{Lead: terminal.Choice{EngineID: "played", ModelID: "small"}})
	time.Sleep(playedChange + soon)
	began = time.Now()
	var first time.Duration
	for ev := range needs.Send(t.Context(), terminal.Message{Text: "Now", Engine: "played", Model: "small"}) {
		if ev.Kind == terminal.Failed {
			t.Fatal(ev.Text)
		}
		if ev.Kind == terminal.TextPiece && first == 0 {
			first = time.Since(began)
		}
	}
	if first == 0 || first > playedWord+soon {
		t.Errorf("the first word came after %v", first)
	}
	if r.modelsRead() {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	if all := e.chats(r.opened.Folder); all[0].Model != "" {
		t.Errorf("not the engine that waited: %+v", all)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) { // and the asking ends
		all, _, err := needs.Engines(t.Context())
		if err != nil || len(all) != 1 || time.Now().After(end) {
			t.Fatalf("the whole list did not come: %+v %v", all, err)
		}
		if !all[0].Coming {
			if len(all[0].Models) != 8 || len(all[0].Models[0].Levels) != 3 {
				t.Errorf("not the whole list: %+v", all[0].Models)
			}
			return
		}
	}
}

// waking is two engines. Nobody is signed in to the first until SignIn, and the second needs
// long to tell its models.
type waking struct {
	twoEngines
	in  *atomic.Bool
	may chan struct{}
}

func (w waking) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	if engine == "codex" {
		select {
		case <-w.may:
		case <-ctx.Done():
		}
		return engines.Models{Read: true, List: []engines.Model{{ID: "gpt", Name: "GPT"}}}, nil
	}
	if !w.in.Load() {
		return engines.Models{}, &engines.Failure{Text: "Nobody is signed in."}
	}
	return w.twoEngines.ModelsOf(ctx, engine, account)
}

func (w waking) SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure) {
	w.in.Store(true)
	return w.twoEngines.SignIn(ctx, engine, account)
}

// Who signs in while the engines are still being asked gets that engine, not the answer from
// before the sign-in.
func TestSignInWhileTheEnginesAreAsked(t *testing.T) {
	alone(t)
	e := waking{twoEngines{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}}, &atomic.Bool{}, make(chan struct{})}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	if all, _, err := needs.Engines(t.Context()); err != nil || !slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.Coming }) {
		t.Fatalf("nothing is asked: %+v %v", all, err)
	}
	for l := range needs.SignIn(t.Context(), "claude") {
		if l.Failed {
			t.Fatal(l.Line)
		}
	}
	close(e.may)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		all, _, err := needs.Engines(t.Context())
		if err != nil || time.Now().After(end) {
			t.Fatalf("%+v %v", all, err)
		}
		if slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.Coming }) {
			continue
		}
		if len(all) != 2 || !slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.ID == "claude" && len(e.Models) == 1 }) {
			t.Fatalf("not the engine of the sign-in: %+v", all)
		}
		return
	}
}

// another is the played engine with a second account, whose models are known only by name.
type another struct{ slow }

func (a another) Accounts() []engines.Account {
	return append(a.slow.Accounts(), engines.Account{Engine: "claude", Title: "Claude Code", ID: "second", Name: "second", SignIn: engines.SignedIn})
}

func (a another) Known(engine, account string) engines.Models {
	if engine != "claude" || account != "second" {
		return engines.Models{}
	}
	return engines.Models{List: []engines.Model{{ID: "own", Name: "Its Own"}}}
}

// The names of the models are those of the chosen account, in both windows and in the steps.
func TestModelsOfTheChosenAccount(t *testing.T) {
	alone(t)
	e := another{slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	if _, title := r.titlesOf("claude", "own"); title != "" {
		t.Fatalf("told of the usual account: %q", title)
	}
	groups, err := r.settings.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	option := ""
	for _, g := range groups {
		for _, s := range g.Settings {
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if s.ID == "accounts" && strings.Contains(o.Name, "second") {
						option = o.ID
					}
				}
			}
		}
	}
	if err := r.settings.Set(t.Context(), "accounts", option); err != nil {
		t.Fatal(err)
	}
	p := visit(t, r)
	p.until("its model on the page", rawHas("Its Own"))
	all, _, err := r.needsOfTerminal(nil).Engines(t.Context())
	if err != nil || len(all) != 1 || !all[0].Coming || len(all[0].Models) != 1 || all[0].Models[0].Name != "Its Own" {
		t.Errorf("not in the terminal: %+v %v", all, err)
	}
	if _, title := r.titlesOf("claude", "own"); title != "Its Own" {
		t.Errorf("a step would say %q", title)
	}
}

// Files that the user changes are offered for a review as soon as the page looks, and no
// longer once they are as they were, without any job.
func TestOwnFilesAreNoticedWithoutAJob(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	const theirs = "Changes in no commit yet"
	look := func(what, content string, offered bool) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := p.get("/api/places/work?what=own"); !strings.Contains(got, "done") {
			t.Fatal(got)
		}
		p.until(what, func(f frame) bool { return strings.Contains(f.raw, theirs) == offered })
		all, err := r.needsOfTerminal(nil).Work.Sources(t.Context())
		if err != nil || slices.ContainsFunc(all, func(s terminal.Source) bool { return strings.Contains(s.Name, theirs) }) != offered {
			t.Errorf("%s: the terminal has %+v %v", what, all, err)
		}
	}
	p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	look("nothing of the user's", "package main\n", false)
	look("the user's change", "package other\n", true)
	look("nothing any more", "package main\n", false)
	look("the next change, as long as the file was", "package mine\n", true)
	if runs, err := r.work.Runs(); err != nil || len(runs) != 0 {
		t.Fatalf("a job ran: %+v %v", runs, err)
	}
}

// What the user keeps is told to the lead's open session with the next message, and only
// once; one that goes on after a restart is told it too. The played engine says so when a
// message begins with the news.
func TestKeptIsKnownInTheOpenConversation(t *testing.T) {
	script := walk(t, "# What Marshal itself writes to an engine.\n", `remembers

when it begins: The memory of this project was changed since you last heard of it
  say: I have heard the news.

when it begins: This is how the memory of this project stands now
  say: I have heard it all.
`)
	folder, state := t.TempDir(), t.TempDir()
	begins := func() (*root, *page, frame) {
		alone(t)
		t.Setenv("MARSHAL_PLAYED_ENGINE", script)
		e := engines.New()
		e.StartWith(serveHere)
		r := beginWith(t, e, folder, state)
		p := visit(t, r)
		return r, p, p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	}
	heard := func(p *page, f frame, turns int, want string) frame {
		t.Helper()
		p.say(f, "Hello again")
		f = p.until("the reply", ended(turns))
		all := ""
		for _, b := range f.Thread.Turns[turns-1].Blocks {
			all += b.Text
		}
		if want == "" && strings.Contains(all, "I have heard") || !strings.Contains(all, want) {
			t.Errorf("reply %d is %q instead of %q", turns, all, want)
		}
		return f
	}
	t.Setenv(stateVariable, state) // the tools run in this process
	r, p, f := begins()
	p.say(f, "remember")
	f = p.until("the proposal", func(f frame) bool { return ended(1)(f) && len(f.Places.Memory.Waiting) == 1 })
	f = heard(p, f, 2, "") // what still waits is no news
	one := f.Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	f = heard(p, f, 3, "I have heard the news.")
	heard(p, f, 4, "")
	r.close()

	r, p, f = begins()
	defer r.close()
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the conversation", func(f frame) bool { return len(f.Thread.Turns) == 4 })
	f = heard(p, f, 5, "I have heard it all.")
	heard(p, f, 6, "")
}

// Both models of a conversation are told, in front of the user's words; and nothing is told
// while Settings say that nothing is remembered.
func TestKeptIsKnownToBothModels(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	turns := 0
	both := func(told bool, title string) {
		t.Helper()
		turns++
		p.say(f, "Look at it")
		f, _ = p.both("both replies", turns)
		for _, engine := range []string{"claude", "codex"} {
			text := d.last(t, engine).text
			if strings.Contains(text, "Kept now, because the user confirmed it") != told || strings.Contains(text, title) != told || !strings.HasSuffix(text, "Look at it") {
				t.Errorf("message %d to %s: %q", turns, engine, text)
			}
		}
	}
	keep := func(title string) {
		t.Helper()
		p.do("memory", "propose", map[string]any{"title": title, "body": "Everywhere.", "kind": "preference"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	both(false, "Use tabs")
	keep("Use tabs")
	both(true, "Use tabs")
	both(false, "Use tabs")
	p.do("settings", "set", map[string]any{"id": "memory", "option": "off"})
	keep("Short lines")
	both(false, "Short lines")
	p.do("settings", "set", map[string]any{"id": "memory", "option": "on"})
	both(true, "Short lines")
	// A new conversation is told once what is kept, with its introduction.
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	p.say(f, "Look at it")
	p.both("the first reply", 1)
	if text := d.last(t, "claude").text; strings.Count(text, "Use tabs") != 1 || strings.Contains(text, "This is how the memory of this project stands now") {
		t.Errorf("not told once: %q", text)
	}
}

// An earlier Marshal's conversation stays whole on the page while it is open, and so does the
// new one that went on from it, also when it is opened again.
func TestEarlierConversationStaysWhole(t *testing.T) {
	folder := t.TempDir()
	old := filepath.Join(folder, ".marshal")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "marshal-chat-tail.json"), []byte(`{"messages":[{"role":"owner","text":"First"},{"role":"marshal","text":"One."},`+
		`{"role":"owner","text":"Second"},{"role":"marshal","text":"Two."},{"role":"owner","text":"Third"},{"role":"marshal","text":"Three."}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	stays := func(what string, f frame, want ...string) frame {
		t.Helper()
		shown := func(f frame) (all []string) {
			for _, one := range f.Thread.Turns {
				all = append(all, one.Prompt)
			}
			return all
		}
		if !slices.Equal(shown(f), want) { // a frame comes only when something is new
			f = p.until(what, func(f frame) bool { return slices.Equal(shown(f), want) })
		}
		for end := time.After(2500 * time.Millisecond); ; { // the page is brought up to date each second
			select {
			case f = <-p.frames:
				if got := shown(f); !slices.Equal(got, want) {
					t.Fatalf("%s: %q", what, got)
				}
			case <-end:
				return f
			}
		}
	}
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = stays("the old conversation", f, "First", "Second", "Third")
	p.say(f, "Fourth")
	f = p.until("the reply", ended(4))
	f = stays("the new conversation", f, "First", "Second", "Third", "Fourth")
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	all, err := r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one new conversation: %+v %v", all, err)
	}
	p.conversation(f, "resume", all[0].ID)
	stays("the new conversation, opened again", f, "First", "Second", "Third", "Fourth")
}

// A start clears the temporary folders of a Marshal that does not live any more, and leaves
// those of a living one and everything that is not Marshal's.
func TestStartClearsWhatAKilledMarshalLeft(t *testing.T) {
	in, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", in)
	// folder is one as Marshal makes it: its lock goes with the process, its socket stays.
	folder := func(name string, more ...string) string {
		path := filepath.Join(in, name)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, file := range append(more, "alive") {
			if err := os.WriteFile(filepath.Join(path, file), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		door, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(path, "work"), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		door.SetUnlinkOnClose(false)
		door.Close()
		return path
	}
	killed, lives, foreign := folder("marshal-1"), folder("marshal-2"), folder("marshal-3", "notes.txt")
	lock, err := os.Open(filepath.Join(lives, "alive"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	p.until("the page", func(f frame) bool { return f.Conversation.ID != "" })
	for path, stays := range map[string]bool{killed: false, lives: true, foreign: true} {
		if _, err := os.Stat(path); os.IsNotExist(err) == stays {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// While the earlier Marshal still runs, nobody says that its Auto run was closed; the first
// start without it does.
func TestRunOfARunningMarshalIsNotClosed(t *testing.T) {
	folder, state := leftInAuto(t), t.TempDir()
	lock, err := os.Create(filepath.Join(folder, ".marshal", "runtime-owner.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, runs := range []bool{true, false} {
		r, _ := begin(t, folder, state)
		notes := strings.Join(r.before.notes, "\n")
		if strings.Contains(notes, "still has this folder open") != runs || strings.Contains(notes, "marshal/run-1/a") == runs {
			t.Errorf("the earlier one runs: %v, and it says %q", runs, notes)
		}
		r.close()
		lock.Close()
	}
}
