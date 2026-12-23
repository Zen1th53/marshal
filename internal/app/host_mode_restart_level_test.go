package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The owner chose a thinking level and then another work mode, which starts a
// new process of the provider. His level goes along only where it still means
// the same: for the same model, and while the provider offers it.
func TestLevelAfterAModeChangeNeedsTheSameOffer(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*chattransport.Facts) // what the new process offers
		level  control.Ref
		owners bool
	}{
		{"the same offer", func(*chattransport.Facts) {}, "low", true},
		{"another model", func(f *chattransport.Facts) { f.Model.Current = "large" }, "high", false},
		{"the level is gone", func(f *chattransport.Facts) { f.Level.List = []string{"high", "max"} }, "high", false},
		{"no levels at all", func(f *chattransport.Facts) { f.Level = chattransport.LevelFacts{List: []string{}} }, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			hostTestHome(t)
			h := serveTestHost(t, diffTestRepo(t))
			offers := someOffers()
			offers.Level.Current = "high"
			launch := marshalTestLaunch(t, func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
				d := newHostChatDriver(allAbilities)
				d.Driver = d.script.Driver(o)
				return &hostedFake{hostChatDriver: d, offers: offers}, nil
			})
			launch.WorkMode = "manual"
			first, _, err := h.LaunchNativeChat(t.Context(), launch)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.operation(first.ConversationID(), control.ChooseLevel{Level: "low"}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.NativeTransport().StopNativeChatForMode("auto"); err != nil {
				t.Fatal(err)
			}
			c.change(&offers)
			launch.WorkMode = "auto"
			next, _, err := h.LaunchNativeChat(t.Context(), launch)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := h.operation(next.ConversationID(), control.ReadFacts{})
			if err != nil {
				t.Fatal(err)
			}
			got := reply.Facts.Level
			if got.Current != c.level || (got.ChosenBy == control.ChosenByOwner) != c.owners {
				t.Errorf("%+v, want %q, the owner's: %v", got, c.level, c.owners)
			}
		})
	}
}
