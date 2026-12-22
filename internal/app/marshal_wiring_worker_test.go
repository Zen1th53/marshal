package app

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/openacp"
	"github.com/Zen1th53/marshal/internal/project"
)

// OpenCode workers speak the protocol, and every worker gets Marshal's settings
// at its launch.
func TestWiredWorkerDrivers(t *testing.T) {
	fixture, _ := marshalFixture(t, 1)
	r := &Runtime{store: fixture.Store, layout: project.Layout{Root: fixture.Repository, Worktrees: fixture.Worktrees}}
	s, err := r.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "owner", nil }})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Drivers) != 4 {
		t.Fatalf("%d drivers", len(s.Drivers))
	}
	for name, d := range s.Drivers {
		switch d := d.(type) {
		case driver.Native:
			if name == "opencode" || d.Provider != name || d.ConfigureLaunch == nil {
				t.Errorf("%s: %+v", name, d)
			}
		case *openacp.Driver:
			if name != "opencode" || d.ConfigureLaunch == nil || d.Version == "" {
				t.Errorf("%s: %+v", name, d)
			}
		default:
			t.Errorf("%s: unexpected driver %T", name, d)
		}
	}
}

// A driver without a provider CLI of its own is left as it is.
func TestOtherDriversTakeNoLaunchSettings(t *testing.T) {
	d := driver.Governed{Provider: "opencode"}
	got := configureWorkerLaunch(d, func(context.Context, driver.Request, []string, []string) ([]string, []string, func(), error) {
		return nil, nil, nil, nil
	})
	if g, ok := got.(driver.Governed); !ok || g.Provider != "opencode" {
		t.Fatalf("%T", got)
	}
}
