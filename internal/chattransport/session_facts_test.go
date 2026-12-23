package chattransport_test

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestFactsOffer(t *testing.T) {
	f := chattransport.Facts{
		Model: chattransport.ModelFacts{List: []chattransport.ModelOption{{ID: "a"}, {}}},
		Level: chattransport.LevelFacts{List: []string{"high"}},
		Mode:  chattransport.ModeFacts{List: []chattransport.ModeOption{{ID: "plan"}, {ID: "free", Forbidden: "it never asks"}}},
	}
	for _, c := range []struct {
		option chattransport.Option
		value  string
		ok     bool
	}{
		{chattransport.OptionModel, "a", true}, {chattransport.OptionModel, "b", false}, {chattransport.OptionModel, "", false},
		{chattransport.OptionLevel, "high", true}, {chattransport.OptionLevel, "low", false},
		{chattransport.OptionMode, "plan", true}, {chattransport.OptionMode, "free", false}, {chattransport.OptionMode, "x", false},
		{"", "a", false},
	} {
		choice := chattransport.Choice{Option: c.option, Value: c.value}
		err := f.Offers(choice)
		if c.ok != (err == nil) || err != nil && !(errors.Is(err, chattransport.ErrRefused) && errors.Is(err, chattransport.ErrNotOffered)) {
			t.Errorf("%+v: %v", choice, err)
		}
		if err := (chattransport.Facts{}).Offers(choice); err == nil {
			t.Errorf("%+v is offered by a provider that said nothing", choice)
		}
	}
}

// A new report replaces the old one, so something can become unknown again.
func TestFactsViewTakesWholeReports(t *testing.T) {
	var v chattransport.FactsView
	see := func(generation uint64, f *chattransport.Facts) bool {
		return v.Apply(chattransport.Observation{Generation: generation, Facts: f})
	}
	if !see(3, &chattransport.Facts{Account: "a…@example.com", Plan: "synthetic"}) || see(3, nil) {
		t.Fatal("only a report changes the facts")
	}
	if !see(3, &chattransport.Facts{SignIn: chattransport.SignedOut}) {
		t.Fatal("the second report was ignored")
	}
	if f, _ := v.Facts(); f.Account != "" || f.Plan != "" || f.SignIn != chattransport.SignedOut {
		t.Fatalf("after signing out: %+v", f)
	}
	if see(2, &chattransport.Facts{Plan: "old"}) || !see(4, nil) {
		t.Fatal("only a newer process changes the facts")
	}
	if f, generation := v.Facts(); generation != 4 || f.SignIn != chattransport.SignInUnknown {
		t.Fatalf("a new process: %d %+v", generation, f)
	}
}

func TestUsageRate(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for _, c := range []struct {
		used *chattransport.Usage
		want float64
	}{
		{nil, 0}, {&chattransport.Usage{}, 0}, {&chattransport.Usage{OutputTokens: n(5)}, 0}, {&chattransport.Usage{ModelMs: n(5)}, 0},
		{&chattransport.Usage{OutputTokens: n(0), ModelMs: n(5)}, 0}, {&chattransport.Usage{OutputTokens: n(5), ModelMs: n(0)}, 0},
		{&chattransport.Usage{OutputTokens: n(30), ModelMs: n(1500)}, 20},
	} {
		if rate, ok := c.used.Rate(); rate != c.want || ok != (c.want > 0) {
			t.Errorf("%+v: %v %v", c.used, rate, ok)
		}
	}
}
