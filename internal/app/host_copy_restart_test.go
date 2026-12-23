package app

import (
	"context"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A copy, and the conversation made by going back, are still there after the
// host ended: each goes on in its own session of the provider with the text it
// had, also when nobody wrote in it before.
func TestCopiesOutliveTheHost(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	script := newHostChatDriver(chattransport.Capabilities{Resume: true, Fork: true}).script
	var asked string
	serve := func() *servedHost {
		h := serveTestHost(t, root)
		if err := h.BindChatOpener(func(ctx context.Context, id string, _ bool) (HostConversation, error) {
			c, err := h.EarlierConversation(ctx, id)
			if err != nil {
				return c, err
			}
			its := &hostChatDriver{script: script, sent: map[string][]chattransport.Attachment{}}
			session, err := h.Sessions().Open(ctx, HostSessionStart{ID: c.ID, Provider: "fake", Again: true, Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
				_, err := its.factory()(o)
				return backDriver{its, &asked}, err
			}})
			if err != nil {
				return c, err
			}
			return session.State().Conversation, nil
		}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	said := func(h *servedHost, id string) (texts []string) {
		t.Helper()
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

	h := serve()
	driver := &hostChatDriver{script: script, sent: map[string][]chattransport.Attachment{}}
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "first", Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		_, err := driver.factory()(o)
		return backDriver{driver, &asked}, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: h, driver: driver}
	for _, id := range []string{"one", "two"} {
		chat.say(id)
		chat.received(id)
		driver.Finish()
		chat.idle()
	}
	made := func(op control.SessionOperation) string {
		t.Helper()
		reply, err := h.operation("first", op)
		if err != nil {
			t.Fatal(err)
		}
		return string(reply.Session.Session)
	}
	copied, back := made(control.CopySession{}), made(control.RewindSession{Turn: "two"})
	h.end()

	h = serve()
	before := len(script.Launches())
	for _, tc := range []struct {
		id   string
		text []string
	}{{back, []string{"text of one"}}, {copied, []string{"text of one", "text of two"}}, {"first", []string{"text of one", "text of two"}}} {
		if _, err := h.operation(tc.id, control.ResumeSession{}); err != nil {
			t.Fatalf("%s does not go on: %v", tc.id, err)
		}
		if got := said(h, tc.id); !slices.Equal(got, tc.text) {
			t.Errorf("%s has %q", tc.id, got)
		}
	}
	started := script.Launches()[before:]
	if slices.Sort(started); len(slices.Compact(started)) != 3 {
		t.Errorf("the provider went on in %q; want a session of its own for each", started)
	}
}
