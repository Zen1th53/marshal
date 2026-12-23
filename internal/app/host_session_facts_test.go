package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

func TestSessionFacts(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	used := int64(1000)
	offers := someOffers()
	offers.CLIVersion, offers.Plan, offers.SignIn, offers.Title = "1.2.3", "Pro", chattransport.SignedOut, "My talk"
	offers.Model.List = append(offers.Model.List, chattransport.ModelOption{ID: "/not/an/id", Name: "Odd"})
	offers.Context = chattransport.ContextFacts{Used: &used, At: time.Now()}
	offers.Steps = []chattransport.Step{{Text: "first", State: chattransport.StepDone}}
	offers.Helpers = []chattransport.Helper{}
	offers.Servers = []chattransport.ToolServer{{Name: "tools", State: chattransport.ServerFailed}, {Name: "quiet"}}
	chat, fake := openHosted(t, h, "chat", sessiontest.NewProvider(allAbilities), offers, hostRules{})
	chat.until("the facts arrive", func() bool { return chat.facts().Plan == "Pro" })

	f := chat.facts()
	if f.Provider != "fake" || f.Generation != 1 || f.CLIVersion != "1.2.3" || f.SignedIn == nil || *f.SignedIn || f.Title != "My talk" {
		t.Errorf("%+v", f)
	}
	if len(f.Model.Options) != 2 || f.Model.ChosenBy != control.ChosenByDefault || len(f.Level.Options) != 2 || f.Level.ChosenBy != "" {
		t.Errorf("model %+v, level %+v", f.Model, f.Level)
	}
	// A kind that nobody said is not made up, and an odd name does not cost the whole reply.
	if len(f.Commands) != 1 || f.Commands[0].Name != "compact" || f.Commands[0].Kind != "" {
		t.Errorf("%+v", f.Commands)
	}
	if f.Context == nil || *f.Context.Used != 1000 || f.Context.Size != nil || len(f.Todo) != 1 || f.Todo[0].State != "done" {
		t.Errorf("%+v %+v", f.Context, f.Todo)
	}
	if f.Helpers == nil || len(f.Helpers) != 0 || len(f.ToolServers) != 2 || *f.ToolServers[0].Connected || f.ToolServers[1].Connected != nil {
		t.Errorf("%+v %+v", f.Helpers, f.ToolServers)
	}
	if !*f.Can.Steer || *f.Can.Copy || f.Turn != nil || f.Usage != nil || f.Signals.ReadsLimits != nil {
		t.Errorf("%+v %+v %+v", f.Can, f.Turn, f.Usage)
	}

	chat.say("one")
	chat.received("one")
	if f := chat.facts(); f.Turn == nil || f.Turn.ID != "one" || f.Turn.State != hostedTurnRunning || f.Turn.StartedAt == nil || f.Turn.FirstWordsAt != nil {
		t.Errorf("%+v", f.Turn)
	}
	fake.Say("hello")
	fake.FinishUsing(50, 2000)
	chat.idle()
	f = chat.facts()
	if f.Turn.State != hostedTurnEnded || f.Turn.FirstWordsAt == nil || f.Usage == nil || *f.Usage.OutputTokens != 50 || *f.Usage.ModelTime != 2*time.Second {
		t.Errorf("%+v %+v", f.Turn, f.Usage)
	}

	fake.Report(chattransport.Facts{})
	chat.until("nothing is known", func() bool { return chat.facts().Plan == "" })
	if f := chat.facts(); f.SignedIn != nil || f.Commands != nil || f.Model.Options != nil || f.Context != nil || f.Helpers != nil || f.ToolServers != nil || f.Todo != nil {
		t.Errorf("unknown became known: %+v", f)
	}
}

func TestFirstWordsLeaveOutTheOwnersTime(t *testing.T) {
	start := time.Now()
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	d := &hostedDriver{turn: &hostedTurn{id: "one", state: hostedTurnRunning, started: start}}
	see := func(o chattransport.Observation) chattransport.Observation {
		o.Turn = "one"
		d.followTurnLocked(&o)
		return o
	}
	// Two cards at once count once.
	see(chattransport.Observation{At: at(2), Ask: &chattransport.PermissionAsk{ID: "a"}})
	see(chattransport.Observation{At: at(3), Ask: &chattransport.PermissionAsk{ID: "b"}})
	d.turn.answered("a", at(20))
	d.turn.answered("b", at(32))
	words := see(chattransport.Observation{At: at(34), Event: &chattransport.Event{Kind: chattransport.EventText, Text: "done"}})
	if words.OwnerTook != 30*time.Second || !d.turn.first.Equal(at(4)) {
		t.Errorf("the owner took %v, first words after %v", words.OwnerTook, d.turn.first.Sub(start))
	}
}
