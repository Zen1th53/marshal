package engines

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// slowly is a played engine that takes its time as a real one does: to start, to change its
// model, and to think of the first word. many is how many models it has.
func slowly(t *testing.T, many int) *Head {
	t.Helper()
	h, _ := playedHead(t, "slow.play")
	h.reach.faster = 0
	script := "speed: 10ms\nstarts in: 1500ms\nchanges in: 1s\nremembers\n"
	for i := range many {
		script += fmt.Sprintf("model: m%d | Model %d | | low, medium*\n", i, i)
	}
	script += "mode: ask | Ask first | | asks for everything\nmode: free | Free | | asks nothing\notherwise\n  wait: 1s\n  say: Well.\n"
	if err := os.WriteFile(os.Getenv(playedVariable), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	return h
}

// thinks is how long that engine takes from the message to its first word.
const thinks = time.Second

// firstWord sends a message and returns when its first word came. The reply is read to its
// end, and has to name the model.
func firstWord(t *testing.T, h *Head, s Session, model string) (after time.Duration) {
	t.Helper()
	sent := time.Now()
	var last Event
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if last = e; e.Kind == KindText && after == 0 {
			after = time.Since(sent)
		}
	}
	if last.Kind != KindFinished || last.Finished.Model != model || after == 0 {
		t.Fatalf("%v, %+v", after, last)
	}
	return after
}

func inTime(t *testing.T, what string, after time.Duration) {
	t.Helper()
	if after > thinks+tooLate {
		t.Errorf("%s: the first word came after %v, %v later than the engine needs", what, after, after-thinks)
	}
}

func opened(t *testing.T, h *Head, o Order) Session {
	t.Helper()
	o.Engine, o.Folder = playedEngine, os.TempDir()
	s, failed := h.OpenTelling(t.Context(), o, nil)
	if failed != nil {
		t.Error(failed.Text)
	}
	return s
}

// The session that waits follows the choice of another model: the change is done before the
// message, and the engine is not started again.
func TestFirstWordOfAnotherModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 3)
		s := opened(t, h, Order{})
		began := time.Now()
		if _, failed := h.SetModel(t.Context(), s, "m2", "low"); failed != nil {
			t.Fatal(failed.Text)
		}
		if took := time.Since(began); took != 2*time.Second { // the model and the level; a start is 1.5 s more
			t.Errorf("the change took %v", took)
		}
		if model, effort := h.Chosen(s); model != "m2" || effort != "low" {
			t.Errorf("%q, %q", model, effort)
		}
		inTime(t, "another model", firstWord(t, h, s, "Model 2"))
	})
}

// A message two seconds after the start does not wait for the list of 17 models, whichever
// of the two was asked for first. The names are there long before the list is.
func TestFirstWordSoonAfterTheStart(t *testing.T) {
	for _, listFirst := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h := slowly(t, 17)
			began, listed := time.Now(), make(chan time.Duration, 1)
			list := func() {
				all, failed := h.ModelsOf(context.Background(), playedEngine, "")
				if failed != nil || len(all.List) != 17 || len(all.List[16].Efforts) != 2 {
					t.Errorf("%+v %+v", all, failed)
				}
				listed <- time.Since(began)
			}
			if listFirst {
				go list()
				synctest.Wait()
			}
			ready := make(chan Session, 1)
			go func() { ready <- opened(t, h, Order{}) }()
			synctest.Wait()
			if !listFirst {
				go list()
			}
			time.Sleep(2 * time.Second)
			one := h.Engines()[3]
			if len(one.Models.List) != 0 || one.Models.Read || len(one.Soon.List) != 17 || one.Soon.List[16].Name != "Model 16" || one.Soon.Read {
				t.Errorf("after two seconds: %+v, %+v", one.Models, one.Soon)
			}
			sent := time.Now()
			s := <-ready
			after := time.Since(sent) + firstWord(t, h, s, "Model 0")
			inTime(t, "two seconds after the start", after)
			if took := <-listed; took < 10*time.Second {
				t.Errorf("the list was there after %v, so this shows nothing", took)
			}
			if one = h.Engines()[3]; len(one.Models.List) != 17 || !one.Models.Read || len(one.Soon.List) != 0 {
				t.Errorf("after the list: %+v, %+v", one.Models, one.Soon)
			}
		})
	}
}

// The list begins only when a session that somebody waits for is open.
func TestListComesSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 2)
		began := time.Now()
		go opened(t, h, Order{Model: "m1"})
		synctest.Wait()
		if _, failed := h.ModelsOf(t.Context(), playedEngine, ""); failed != nil {
			t.Fatal(failed.Text)
		}
		// The session: its start and its model. Then the list: its start and one model.
		if took := time.Since(began); took != 5*time.Second {
			t.Errorf("both took %v", took)
		}
	})
}

// Changes that come quickly one after another are all done, in their order: a mode that is
// chosen while the model is being changed stays, and the last model counts.
func TestChangesInARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 4)
		s := opened(t, h, Order{Mode: "ask"})
		done := make(chan *Failure, 3)
		model := func(id string) {
			_, failed := h.SetModel(context.Background(), s, id, "")
			done <- failed
		}
		go model("m1")
		time.Sleep(300 * time.Millisecond)
		go func() {
			now, failed := h.SetMode(context.Background(), s, "free")
			if now.Now != "free" {
				t.Errorf("%+v", now)
			}
			done <- failed
		}()
		time.Sleep(300 * time.Millisecond)
		go model("m2")
		time.Sleep(time.Millisecond)
		for range 3 {
			if failed := <-done; failed != nil {
				t.Error(failed.Text)
			}
		}
		if now := h.Modes(s).Now; now != "free" {
			t.Errorf("the mode is %q", now)
		}
		inTime(t, "after three changes", firstWord(t, h, s, "Model 2"))
	})
}

// What was chosen for the first session is not told as usual.
func TestSoonOfAChosenModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 3)
		opened(t, h, Order{Model: "m2", Effort: "low"})
		if soon := h.Engines()[3].Soon; len(soon.List) != 3 || soon.Usual != "" || soon.List[2].UsualEffort != "" || len(soon.List[2].Efforts) != 2 {
			t.Errorf("%+v", soon)
		}
	})
}

// A conversation that is opened again goes on in the engine's own one, which can be opened
// before the message.
func TestFirstWordOfAnOldConversation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 2)
		s := opened(t, h, Order{})
		firstWord(t, h, s, "Model 0")
		id := h.EngineID(s)
		h.Close(s)
		if s = opened(t, h, Order{Resume: id}); h.EngineID(s) != id {
			t.Errorf("%q instead of %q", h.EngineID(s), id)
		}
		inTime(t, "an old conversation", firstWord(t, h, s, "Model 0"))
		if _, failed := h.OpenTelling(t.Context(), Order{Engine: playedEngine, Folder: os.TempDir(), Resume: "other"}, nil); failed == nil || !failed.Gone {
			t.Errorf("%+v", failed)
		}
	})
}

// A change of the model leaves the session as if it had been opened so.
func TestSetModel(t *testing.T) {
	ctx := context.Background()
	h, f := headWith(t, "claude", nil)
	f.model = "opus"
	s, failed := h.OpenTelling(ctx, Order{Engine: "claude", Folder: t.TempDir(), Mode: "plan"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if now, failed := h.SetModel(ctx, s, "haiku", ""); failed != nil || now.Now != "plan" {
		t.Errorf("%+v %+v", now, failed)
	}
	if notes := h.Notes(s); len(notes) != 1 || !strings.Contains(notes[0], "Sonnet") {
		t.Errorf("notes: %q", notes)
	}
	if model, _ := h.Chosen(s); model != "haiku" {
		t.Errorf("it is set to %q", model)
	}
	if _, failed := h.SetModel(ctx, s, "", ""); failed != nil {
		t.Error(failed.Text)
	}
	if model, _ := h.Chosen(s); model != "opus" || len(h.Notes(s)) != 0 {
		t.Errorf("%q, %q", model, h.Notes(s))
	}
	if _, failed := h.SetModel(ctx, s, "gpt", ""); failed == nil || failed.Text != "Claude Code does not offer the model gpt." {
		t.Errorf("%+v", failed)
	}
	if _, failed := h.SetModel(ctx, "other", "opus", ""); failed == nil {
		t.Error("a session that is not open")
	}
}

// The mode that a model takes with it comes back with the next one, and is no news before.
func TestSetModelKeepsTheMode(t *testing.T) {
	ctx := context.Background()
	for _, chosen := range []string{"", "auto"} {
		h, f := headWith(t, "claude", nil)
		f.manual = "haiku"
		news := make(chan Modes, 9)
		s, failed := h.OpenTelling(ctx, Order{Engine: "claude", Folder: t.TempDir(), Mode: chosen, ModesChanged: func(m Modes) { news <- m }}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		now, failed := h.SetModel(ctx, s, "haiku", "")
		if chosen == "" && (failed != nil || now.Now != "default") {
			t.Errorf("without a choice: %+v %+v", now, failed)
		}
		if chosen != "" && failed == nil { // an opening fails with it as well
			t.Errorf("the chosen mode was lost: %+v", now)
		}
		if now, failed = h.SetModel(ctx, s, "opus", ""); failed != nil || now.Now != "auto" {
			t.Errorf("%q: back again: %+v %+v", chosen, now, failed)
		}
		if _, failed = h.SetMode(ctx, s, "plan"); failed != nil {
			t.Fatal(failed.Text)
		}
		if now, failed = h.SetModel(ctx, s, "haiku", ""); failed != nil || now.Now != "plan" {
			t.Errorf("%q: another mode since: %+v %+v", chosen, now, failed)
		}
		time.Sleep(20 * time.Millisecond)
		if len(news) != 0 {
			t.Errorf("%q: told %+v", chosen, <-news)
		}
	}
}

// Without an effort the engine takes its own again, or it is said that it cannot.
func TestSetModelWithoutAnEffort(t *testing.T) {
	ctx := context.Background()
	try := func(engine string, byItself bool, first, want string) {
		t.Helper()
		h, f := headWith(t, engine, nil)
		if f.byItself = byItself; byItself {
			f.level = "default"
		}
		s, failed := h.OpenTelling(ctx, Order{Engine: engine, Folder: t.TempDir(), Effort: first}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		if first == "" {
			if _, failed = h.SetModel(ctx, s, "opus", "high"); failed != nil {
				t.Fatal(failed.Text)
			}
		}
		if _, effort := h.Chosen(s); effort != "high" {
			t.Errorf("%s: chosen, but %q", engine, effort)
		}
		_, failed = h.SetModel(ctx, s, "fable", "")
		if _, effort := h.Chosen(s); want != "" && (failed != nil || effort != want) || want == "" && failed == nil {
			t.Errorf("%s from %q: %q, %+v", engine, first, effort, failed)
		}
	}
	try("claude", true, "", "default")
	try("claude", true, "high", "") // it was started with it
	try("codex", false, "", "medium")
	try("codex", false, "high", "medium")
}

// Without an effort a model runs with its own usual one and not with that of the first model:
// while nobody knows it yet, and also after another one was chosen.
func TestEffortOfAnotherModel(t *testing.T) {
	ctx := context.Background()
	h, _ := playedHead(t, "walk.play")
	s, failed := h.OpenTelling(ctx, Order{Engine: playedEngine, Folder: t.TempDir()}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	for _, listed := range []bool{false, true} {
		if listed {
			if _, failed := h.ModelsOf(ctx, playedEngine, ""); failed != nil {
				t.Fatal(failed.Text)
			}
		}
		for _, c := range [][3]string{{"middle", "", "medium"}, {"large", "", "high"}, {"large", "low", "low"}, {"middle", "", "medium"}, {"small", "", ""}, {"middle", "", "medium"}, {"", "", "high"}} {
			if _, failed := h.SetModel(ctx, s, c[0], c[1]); failed != nil {
				t.Fatalf("listed %v, %q: %s", listed, c, failed.Text)
			}
			if _, effort := h.Chosen(s); effort != c[2] {
				t.Errorf("listed %v, %q: it runs with %q", listed, c, effort)
			}
		}
	}
}

// Codex keeps its effort with another model. One that lacks it in between changes neither
// what the list says nor what the session goes back to.
func TestEffortThatIsKept(t *testing.T) {
	ctx := context.Background()
	h, _ := headWith(t, "codex", nil)
	anew(h, "codex", func(f *fake) { f.level = "high" })
	s, failed := h.OpenTelling(ctx, Order{Engine: "codex", Folder: t.TempDir()}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	for _, id := range []string{"haiku", "fable"} {
		if _, failed := h.SetModel(ctx, s, id, ""); failed != nil {
			t.Fatal(failed.Text)
		}
	}
	if _, effort := h.Chosen(s); effort != "high" {
		t.Errorf("before the list is read it runs with %q", effort)
	}
	list, failed := h.ModelsOf(ctx, "codex", "")
	if failed != nil || len(list.List) != 3 || list.List[1].UsualEffort != "" || list.List[2].UsualEffort != "high" {
		t.Errorf("%+v %+v", list, failed)
	}
}

// While a reply runs nothing is changed, and a session that only advises stays held.
func TestSetModelRefused(t *testing.T) {
	ctx := context.Background()
	h, f := headWith(t, "claude", func(_ *fake, stop <-chan struct{}) object {
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s, failed := h.OpenTelling(ctx, Order{Engine: "claude", Folder: t.TempDir(), Advises: true}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if now, failed := h.SetModel(ctx, s, "haiku", ""); failed != nil || now.Now != "plan" {
		t.Errorf("as an adviser: %+v %+v", now, failed)
	}
	reply := h.Send(ctx, s, Message{Text: "Go.", Waits: true})
	<-reply
	if _, failed := h.SetModel(ctx, s, "opus", ""); failed == nil || !strings.Contains(failed.Text, "still answering") {
		t.Errorf("%+v", failed)
	}
	h.Cancel(s)
	for range reply {
	}
	f.mu.Lock()
	f.instead = "auto"
	f.mode = "auto"
	f.mu.Unlock()
	if _, failed := h.SetModel(ctx, s, "opus", ""); failed == nil {
		t.Error("an adviser that left its reading mode")
	}
}

func TestLateModeReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := playedHead(t, "slow.play")
		h.reach.faster = 0
		script := "changes in: 31s\nmodel: m | Model\nmode: ask | Ask | | only reads\nmode: free | Free | | asks nothing\notherwise\n  say: Done.\n"
		if err := os.WriteFile(os.Getenv(playedVariable), []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		changed := make(chan Modes, 1)
		s := opened(t, h, Order{ModesChanged: func(m Modes) { changed <- m }})
		began := time.Now()
		now, failed := h.SetMode(t.Context(), s, "free")
		if failed == nil || time.Since(began) != 30*time.Second || now.Now != "ask" {
			t.Fatalf("after %v: %q, %+v", time.Since(began), now.Now, failed)
		}
		if !strings.Contains(failed.Text, "did not confirm") {
			t.Errorf("timeout: %s", failed.Text)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if now := h.Modes(s).Now; now != "free" {
			t.Errorf("after the reply the mode is %q", now)
		}
		select {
		case m := <-changed:
			if m.Now != "free" {
				t.Errorf("reported mode %q", m.Now)
			}
		default:
			t.Error("no mode change reported")
		}
	})
}

func TestLateModelAndEffortReplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := slowly(t, 2)
		for _, want := range []struct{ model, effort string }{{"m1", "medium"}, {"m0", "low"}} {
			s := opened(t, h, Order{})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second/2)
			_, failed := h.SetModel(ctx, s, want.model, want.effort)
			cancel()
			if failed == nil || !strings.Contains(failed.Text, "did not confirm") {
				t.Errorf("timeout: %+v", failed)
			}
			time.Sleep(time.Second)
			if model, effort := h.Chosen(s); model != want.model || effort != want.effort {
				t.Errorf("after the reply: %q, %q, want %+v", model, effort, want)
			}
			h.Close(s)
		}
	})
}
