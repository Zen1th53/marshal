package app

import (
	"bytes"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestOwnerLabelsAndMovesWaitingMessages(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{})
	chat := openHostChat(t, h, "chat", driver)
	chat.say("first")
	chat.received("first")
	chat.say("second")
	chat.say("third")
	run := func(op control.SessionOperation) control.SessionReply {
		t.Helper()
		reply, err := h.operation("chat", op)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	pin, name := true, "Garden"
	run(control.LabelSession{Pinned: &pin})
	run(control.LabelSession{OwnName: &name})
	list := run(control.ListSessions{}).Sessions
	if len(list.Sessions) != 1 || !list.Sessions[0].Pinned || string(list.Sessions[0].OwnName) != name {
		t.Fatalf("list: %+v", list)
	}
	run(control.MoveQueued{First: "second", FirstRevision: 1, Second: "third", SecondRevision: 1})
	driver.Finish()
	chat.received("third#2")
	driver.Finish()
	chat.received("second#2")
	driver.Finish()
	chat.idle()
}

func TestPrivateSessionNameStaysOutOfIndex(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	secret := "synthetic-private-garden"
	driver := newHostChatDriver(chattransport.Capabilities{})
	chat, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: driver.factory(), Secrets: func() []string { return []string{secret} }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.operation("chat", control.LabelSession{OwnName: &secret}); !errors.Is(err, model.ErrPolicyDenied) {
		t.Fatalf("private label: %v", err)
	}
	if err := eachHostRecord(t.Context(), chat.journal, hostSessionIndex, func(r hostlog.Record) error {
		if bytes.Contains(r.Payload, []byte(secret)) {
			t.Error("private label reached the conversation index")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
