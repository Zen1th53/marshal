package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Two turns came and went before anybody read the view. It tells the newest one,
// with its begin and its end; a window reads what both left behind at that end.
func TestViewTellsTheNewestOfTwoTurnsItMissed(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	for _, id := range []string{"one", "two"} {
		if err := view.Send(t.Context(), chattransport.Turn{ID: id, Text: "work", Owner: true}); err != nil {
			t.Fatal(err)
		}
		chat.received(id)
		driver.Finish()
		chat.idle()
	}
	var told []string
	for _, e := range nextEvents(t, view, chattransport.EventResult) {
		if e.Kind == HostTurnBegan || e.Kind == chattransport.EventResult {
			told = append(told, string(e.Kind)+" "+e.TurnID)
		}
	}
	if len(told) != 2 || told[0] != string(HostTurnBegan)+" two" || told[1] != string(chattransport.EventResult)+" two" {
		t.Errorf("the view told %q", told)
	}
}
