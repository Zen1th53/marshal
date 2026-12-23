package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// backDriver is a provider that can also copy up to a message.
type backDriver struct {
	*hostChatDriver
	before *string
}

func (d backDriver) ForkBefore(ctx context.Context, ref chattransport.SessionRef, message string) (chattransport.SessionRef, error) {
	*d.before = message
	return d.Fork(ctx, ref)
}

func TestEarlierConversations(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true, Fork: true})
	var asked string
	open := func(ctx context.Context, id string, _ bool) (HostConversation, error) {
		c, err := h.EarlierConversation(ctx, id)
		if err != nil {
			return c, err
		}
		// Each open conversation has a driver of its own.
		its := &hostChatDriver{script: driver.script, sent: map[string][]chattransport.Attachment{}}
		if id == "first" {
			driver = its
		}
		session, err := h.Sessions().Open(ctx, HostSessionStart{ID: c.ID, Provider: "fake", Again: true, Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			_, err := its.factory()(o)
			return backDriver{its, &asked}, err
		}})
		if err != nil {
			return c, err
		}
		return session.State().Conversation, nil
	}
	if err := h.BindChatOpener(open); err != nil {
		t.Fatal(err)
	}
	list := func() []control.SessionEntry {
		t.Helper()
		reply, err := h.operation("", control.ListSessions{})
		if err != nil {
			t.Fatal(err)
		}
		return reply.Sessions.Sessions
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("a new project has %+v", got)
	}
	chat := openHostChat(t, h, "first", driver)
	chat.say("one")
	chat.received("one")
	chat.refuses(control.CopySession{}, model.ErrConflict, "still working")
	driver.Finish()
	chat.idle()
	chat.refuses(control.RewindSession{Turn: "one"}, model.ErrUnavailable, "does not offer to go back")
	if got := list(); len(got) != 1 || got[0].Title != "text of one" || !*got[0].Open || !*got[0].Copy || *got[0].Rewind {
		t.Fatalf("%+v", got)
	}

	// It was closed and the provider had refused to continue it. The owner asks
	// twice, as two terminals do.
	generation := chat.State().Conversation.Generation
	if err := h.Sessions().CloseSession("first"); err != nil {
		t.Fatal(err)
	}
	if err := h.Sessions().mark(t.Context(), "first", generation, hostlog.CheckpointRefused, "it was busy"); err != nil {
		t.Fatal(err)
	}
	if got := list(); *got[0].Open || got[0].Recovery != (control.SessionRecovery{State: "refused", Reason: "it was busy"}) {
		t.Fatalf("%+v", got)
	}
	for range 2 {
		if _, err := h.operation("first", control.ResumeSession{}); err != nil {
			t.Fatal(err)
		}
	}
	if got := driver.script.Launches(); len(got) != 2 {
		t.Fatalf("the provider was started for %q", got)
	}

	// Back to before the second message: a new conversation with the first one
	// only, while the longer one stays.
	if chat.HostSession, _ = h.Sessions().Session("first"); chat.HostSession == nil {
		t.Fatal("it is not open")
	}
	chat.say("two")
	chat.received("two")
	driver.Finish()
	chat.idle()
	chat.refuses(control.RewindSession{Turn: "one"}, model.ErrInvalid, "first message")
	reply, err := h.operation("first", control.RewindSession{Turn: "two"})
	if err != nil || asked != "two" || reply.Session.Session == "first" {
		t.Fatalf("%+v %v, asked for %q", reply.Session, err, asked)
	}
	said := func(id string) (texts []string) {
		page, err := h.operation(id, control.ReadJournal{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Journal.Records {
			if r.State == "running" {
				texts = append(texts, string(r.Text))
			}
		}
		return texts
	}
	if back, whole := said(string(reply.Session.Session)), said("first"); len(back) != 1 || back[0] != "text of one" || len(whole) != 2 {
		t.Fatalf("the copy has %q, the first one %q", back, whole)
	}
	if got := list(); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if _, err := h.operation("deleted", control.ResumeSession{}); err == nil || !strings.Contains(err.Error(), "no such conversation") {
		t.Fatalf("a deleted conversation: %v", err)
	}
}

// A provider's history that may not be read yet comes with the command that
// allows it.
func TestUnreadHistorySaysHowToAllowIt(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	folder := nativeInventoryFolder("claude", h.runtime.ProjectRoot())
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	// Without a decision one edition reads the folder, so the owner refuses it.
	if err := h.runtime.store.SetOperatorReadGrant(t.Context(), h.runtime.ProjectIdentity(), folder, false); err != nil {
		t.Fatal(err)
	}
	reply, err := h.operation("", control.ListSessions{})
	if err != nil {
		t.Fatal(err)
	}
	const want = "may not be read yet. To allow it for this project: /permission read allow "
	inHome := strings.TrimPrefix(folder, os.Getenv("HOME"))
	if !slices.ContainsFunc(reply.Sessions.Notes, func(n control.Text) bool {
		return strings.Contains(string(n), want) && strings.HasSuffix(string(n), inHome)
	}) {
		t.Errorf("the notes are %q, want one with %q and the folder %s", reply.Sessions.Notes, want, inHome)
	}
}
