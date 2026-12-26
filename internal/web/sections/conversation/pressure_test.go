package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLateStop(t *testing.T) {
	c := New(Needs{})
	defer c.Close()
	c.changed = func() {}
	r := &turn{id: "later", state: "running", cancel: func() { t.Error("stopped a different reply") }}
	c.open.turns = []*turn{r}
	for _, who := range []string{"", "lead"} {
		body, _ := json.Marshal(request{Action: "stop", Turn: "earlier", Conversation: c.open.page, Value: who})
		if got := c.Talk(context.Background(), "provider", body).(reply); got.Status != "refused" || r.stopping {
			t.Error("old stop accepted")
		}
	}
}

func TestStopComparesSavedTurn(t *testing.T) {
	calls := 0
	stop := func(chat, turn string) error {
		calls++
		if chat != "chat" || turn != "original" {
			t.Fatal(chat, turn)
		}
		return errors.New("The reply has already ended.")
	}
	c := New(Needs{StopTurn: stop, Two: &Two{StopTurn: func(chat, turn string, who Who) error {
		if who != OnlySecond {
			t.Fatal(who)
		}
		return stop(chat, turn)
	}}})
	defer c.Close()
	c.changed = func() {}
	r := &turn{id: "shown", kept: "original", state: "running", second: &turn{state: "running"}}
	c.open.kept, c.open.turns = "chat", []*turn{r}
	if c.stop(c.open, r.id) == "" || c.stopOne(c.open, OnlySecond, r.id) == "" || calls != 2 || r.stopping || r.second.stopping {
		t.Error("a stale cancellation was accepted")
	}
}

func TestRepeatedClickAfterManyOthers(t *testing.T) {
	calls := 0
	c := New(Needs{Rename: func(id, title string) error { calls++; return nil }})
	defer c.Close()
	click := func(n int, title string) reply {
		body, _ := json.Marshal(request{Action: "rename", Target: "a", Text: title, Request: strconv.Itoa(n)})
		return c.Talk(context.Background(), "conversation", body).(reply)
	}
	start := time.Now()
	count := 100
	if !testing.Short() {
		count = 5000
	}
	for i := range count {
		if click(i, "O‘zbekcha Ўзбекча Русский 🙂\x01").Status != "done" {
			t.Fatal(i)
		}
	}
	t.Log(count, "clicks", time.Since(start))
	if click(count-1, "other").Status != "refused" {
		t.Error("different request reported as done")
	}
	click(0, "O‘zbekcha Ўзбекча Русский 🙂\x01")
	if calls != count {
		t.Error("repeated an old write")
	}
}

func TestStorageRefusesOrChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blocked")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c := New(Needs{Uploads: func() (string, []string, error) { return path, []string{}, nil }})
	defer c.Close()
	if out := c.Attach(c.open.page, "request", "", "file", nil).(reply); out.Status != "refused" || strings.Contains(out.Text, path) {
		t.Fatal(out)
	}
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatal("overwritten")
	}
	c.uploads = dir
	start := time.Now()
	data := []byte(strings.Repeat("🙂", 1<<20))
	out := c.Attach(c.open.page, "request", "", "../ҳужжат\x7f.txt", data).(reply)
	t.Log(len(data), "bytes", time.Since(start))
	f := c.attached[out.File]
	if out.Status != "done" || !f.intact() {
		t.Fatal("upload failed")
	}
	if strings.ContainsRune(f.Name, 127) {
		t.Error("control character in file name")
	}
	if err := os.WriteFile(f.Path, data[:10], 0600); err != nil {
		t.Fatal(err)
	}
	c.changed = func() {}
	c.open.kept = "known"
	c.open.turns = []*turn{{state: "running"}}
	c.needs.Queue = &Queue{Add: func(Message) error { t.Error("sent damaged file"); return nil }}
	body, _ := json.Marshal(request{Action: "send", Conversation: c.open.page, Files: []string{out.File}})
	if got := c.Talk(context.Background(), "provider", body).(reply); got.Status != "refused" || got.Text == "" {
		t.Error("damaged file accepted")
	}
}

func TestOverlappingWindows(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	c := New(Needs{Open: func(id string) ([]Turn, error) {
		if id == "slow" {
			close(entered)
			<-release
		}
		return nil, nil
	}})
	defer c.Close()
	c.changed = func() {}
	old := c.open.page
	press := func(target string) reply {
		body, _ := json.Marshal(request{Conversation: old, Action: "resume", Target: target})
		return c.Talk(context.Background(), "conversation", body).(reply)
	}
	result := make(chan reply, 1)
	go func() { result <- press("slow") }()
	<-entered
	second := press("other")
	close(release)
	first := <-result
	if second.Status == "done" && first.Status == "done" {
		t.Error("two competing switches both reported success")
	}
	if press("late").Status != "refused" {
		t.Error("old tab changed the current conversation")
	}
}

func TestRestartWhileTakingUploadInventory(t *testing.T) {
	dir := t.TempDir()
	first := New(Needs{Uploads: func() (string, []string, error) { return dir, nil, nil }})
	var path string
	second := New(Needs{Uploads: func() (string, []string, error) {
		if path != "" {
			return dir, []string{path}, nil
		}
		// A queue entry is saved just after the inventory was taken.
		id := first.Attach(first.open.page, "request", "", "queued", []byte("saved")).(reply).File
		path = first.attached[id].Path
		first.Close()
		return dir, []string{}, nil
	}})
	defer second.Close()
	if data, _ := os.ReadFile(path); string(data) != "saved" {
		t.Error("stale inventory removed a queued upload")
	}
}

func TestAnotherTabDismissedFirst(t *testing.T) {
	c := New(Needs{})
	defer c.Close()
	c.changed = func() {}
	c.notices = []string{"Earlier."}
	click := func() { c.Talk(t.Context(), "conversation", []byte(`{"action":"noticed","value":"1","revision":0}`)) }
	click()
	c.notices = append(c.notices, "Later.")
	click()
	if len(c.notices) != 1 || c.notices[0] != "Later." {
		t.Fatal("dismissed a notice unseen in this tab")
	}
}

func TestMapSelectionStaysInItsConversation(t *testing.T) {
	c := New(Needs{})
	defer c.Close()
	c.changed = func() {}
	first := c.open.page
	if why := c.About(first, "shop", "details"); why != "" {
		t.Fatal(why)
	}
	c.show(c.fresh())
	if c.open.pointed != nil || c.About(first, "shop", "details") == "" {
		t.Fatal("new box inherited an earlier selection")
	}
}
