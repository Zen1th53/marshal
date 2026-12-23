package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestFindFiles(t *testing.T) {
	chat, _ := startHosted(t, allAbilities)
	root := chat.host.runtime.ProjectRoot()
	diffTestWrite(t, root, "tracked-too", "x")
	diffTestWrite(t, root, ".env", "SECRET=1")
	reply, err := twice(t, chat, control.FindFiles{Query: "track"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(reply.Files.Files, "tracked") || reply.Files.More {
		t.Errorf("%+v", reply.Files)
	}
	if reply, err := chat.host.operation("", control.FindFiles{Query: "env"}); err != nil || slices.Contains(reply.Files.Files, ".env") || reply.Files.Files == nil {
		t.Errorf("%+v %v", reply.Files, err)
	}
	if reply, err := chat.host.operation("chat", control.FindFiles{Limit: 1}); err != nil || len(reply.Files.Files) != 1 || !reply.Files.More {
		t.Errorf("%+v %v", reply.Files, err)
	}
	chat.refuses(control.FindFiles{Query: strings.Repeat("a", 5000)}, model.ErrInvalid, "too long")
}

func TestFilesInAMessage(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	root := h.runtime.ProjectRoot()
	diffTestWrite(t, root, "notes.md", "what is in the notes\n")
	diffTestWrite(t, root, ".env", "TOKEN=synthetic\n")
	for id, embeds := range map[string]bool{"plain": false, "embeds": true} {
		caps := allAbilities
		caps.EmbeddedFiles = embeds
		chat, _ := openHosted(t, h, id, sessiontest.NewProvider(caps), someOffers(), hostRules{})
		const text = "read @notes.md and @.env and @nothing"
		if _, err := chat.Send(t.Context(), HostMessage{ID: id + "-1", Text: text}); err != nil {
			t.Fatal(err)
		}
		chat.received(id + "-1")
		got := chat.driver.script.Received()[0].Text
		chat.driver.mu.Lock()
		sent := chat.driver.sent[id+"-1"]
		chat.driver.mu.Unlock()
		if strings.Contains(got, "what is in the notes") == embeds || !strings.HasPrefix(got, text) || strings.Contains(got, "synthetic") || !strings.Contains(got, ".env (agents may not read") {
			t.Errorf("%s: %q", id, got)
		}
		if embeds && (len(sent) != 1 || sent[0].Name != "notes.md" || string(sent[0].Data) != "what is in the notes\n") || !embeds && len(sent) != 0 {
			t.Errorf("%s: %+v", id, sent)
		}
		if says := note(chat.facts(), "message-files"); !strings.Contains(says, ".env") {
			t.Errorf("%s: the owner reads %q", id, says)
		}
		// The journal has the message as it was written.
		if kept := chat.transcriptText(); strings.Contains(kept, "added by Marshal") {
			t.Errorf("%s: %s", id, kept)
		}
		chat.driver.Finish()
		chat.idle()
		if _, err := chat.Send(t.Context(), HostMessage{ID: id + "-2", Text: "/compact @notes.md"}); err != nil {
			t.Fatal(err)
		}
		chat.received(id + "-2")
		if got := chat.driver.script.Received()[1].Text; got != "/compact @notes.md" {
			t.Errorf("%s: a command was changed: %q", id, got)
		}
		if says := note(chat.facts(), "message-files"); says != "" {
			t.Errorf("%s: the note stays: %q", id, says)
		}
	}
	d := newHostedDriver(sessiontest.NewProvider(allAbilities).Driver(chattransport.DriverOptions{}), 1, hostedOptions{})
	defer d.Close()
	if turn, _, err := d.withFiles(t.Context(), chattransport.Turn{Text: "@notes.md"}, chattransport.Delivery{}); err != nil || turn.Text != "@notes.md" {
		t.Errorf("a notice of Marshal was changed: %q %v", turn.Text, err)
	}
}
