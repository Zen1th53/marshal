package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// keptByCodex writes conversations that only the provider has, oldest first,
// and lets Marshal read them.
func keptByCodex(t *testing.T, h *servedHost, ids ...string) {
	t.Helper()
	folder := filepath.Join(os.Getenv("CODEX_HOME"), "sessions")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		var text []byte
		for _, line := range []map[string]any{
			{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": h.runtime.ProjectRoot()}},
			{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "Words of " + id}},
		} {
			raw, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			text = append(append(text, raw...), '\n')
		}
		path := filepath.Join(folder, id+".jsonl")
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-len(ids)) * time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	grantTestRead(t, h.runtime, folder)
}

func labelledHost(t *testing.T, ids ...string) (*servedHost, func(string, control.SessionOperation) control.SessionReply, func(int) *control.SessionList) {
	t.Helper()
	hostTestHome(t)
	for _, name := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_DATA_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	h := serveTestHost(t, diffTestRepo(t))
	keptByCodex(t, h, ids...)
	do := func(id string, op control.SessionOperation) control.SessionReply {
		t.Helper()
		reply, err := h.operation(id, op)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	return h, do, func(limit int) *control.SessionList {
		t.Helper()
		return do("", control.ListSessions{Limit: limit}).Sessions
	}
}

func titled(t *testing.T, list *control.SessionList, title string) control.SessionEntry {
	t.Helper()
	for _, e := range list.Sessions {
		if string(e.Title) == title {
			return e
		}
	}
	t.Fatalf("%q is not in %+v", title, list.Sessions)
	return control.SessionEntry{}
}

// A pinned conversation is in the list also when it is older than what fits.
func TestPinnedConversationComesBeforeTheLimit(t *testing.T) {
	_, do, list := labelledHost(t, "old", "middle", "new")
	if got := list(1); len(got.Sessions) != 1 || got.Sessions[0].Title != "Words of new" || !got.More {
		t.Fatalf("before the pin: %+v", got)
	}
	old, pin := string(titled(t, list(0), "Words of old").Session), true
	do(old, control.LabelSession{Pinned: &pin})
	if got := list(1); len(got.Sessions) != 1 || string(got.Sessions[0].Session) != old || !got.Sessions[0].Pinned || !got.More {
		t.Fatalf("after the pin: %+v", got)
	}
	if got := list(3); len(got.Sessions) != 3 || got.More || got.Sessions[1].Title != "Words of new" {
		t.Fatalf("the rest does not stand newest first: %+v", got)
	}
	pin = false
	do(old, control.LabelSession{Pinned: &pin})
	if got := list(1); got.Sessions[0].Title != "Words of new" {
		t.Fatalf("after the pin was taken back: %+v", got)
	}
}

// The owner named and pinned a conversation that only the provider had. When it
// is continued here it keeps both, stands in the list once, and can be renamed
// under either of its IDs.
func TestLabelStaysWhenAConversationIsContinuedHere(t *testing.T) {
	h, do, list := labelledHost(t, "kept", "other")
	earlier, pin, name := string(titled(t, list(0), "Words of kept").Session), true, "Garden"
	do(earlier, control.LabelSession{Pinned: &pin})
	do(earlier, control.LabelSession{OwnName: &name})

	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "mine", Provider: "codex", Driver: driver.factory(), Session: chattransport.Session{SessionID: "kept"}}); err != nil {
		t.Fatal(err)
	}
	check := func(name string) {
		t.Helper()
		got := list(0)
		if len(got.Sessions) != 2 {
			t.Fatalf("%d conversations, want 2: %+v", len(got.Sessions), got.Sessions)
		}
		if first := got.Sessions[0]; first.Session != "mine" || !first.Pinned || string(first.OwnName) != name {
			t.Fatalf("%+v, want it pinned and named %q", first, name)
		}
	}
	check(name)
	name = "Shed"
	do("mine", control.LabelSession{OwnName: &name})
	check(name)
	name = "Porch"
	do(earlier, control.LabelSession{OwnName: &name})
	check(name)
}

// One window pins while another one renames: both stay.
func TestPinAndRenameAtOnce(t *testing.T) {
	h, _, list := labelledHost(t, "kept")
	id, pin, name := string(list(0).Sessions[0].Session), true, "Garden"
	var wait sync.WaitGroup
	for _, op := range []control.LabelSession{{Pinned: &pin}, {OwnName: &name}} {
		wait.Go(func() {
			if _, err := h.operation(id, op); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if got := list(0).Sessions[0]; !got.Pinned || string(got.OwnName) != name {
		t.Fatalf("%+v", got)
	}
}
