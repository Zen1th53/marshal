//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// boardWorkerModels stands for the installed CLIs: what each provider
// offers. No provider is started.
func boardWorkerModels(_ context.Context, provider string) (providers.Catalog, error) {
	efforts := []string{"low", "medium", "high"}
	switch provider {
	case "codex":
		return providers.Catalog{Default: "gpt-6.2-sol", Models: []providers.Model{{ID: "gpt-6.2-sol", Name: "GPT 6.2 Sol", Efforts: efforts, Default: true}}}, nil
	case "claude":
		return providers.Catalog{Models: []providers.Model{{ID: "sonnet-5.5", Name: "sonnet-5.5", Efforts: efforts}, {ID: "opus", Name: "opus", Efforts: efforts}}}, nil
	}
	return providers.Catalog{}, providers.ErrUnknownProvider
}

// /marshal reassign <task> <provider> [model] [effort] on the Board: the
// provider, model and effort travel as one worker to the run command; a
// model the provider does not offer, or an effort it does not know, is
// refused with the allowed values and the task stays where it was.
func TestMarshalReassignOnTheBoardTakesProviderModelAndEffort(t *testing.T) {
	// The Board's command carries the three words as the reassignment's worker.
	if in := taskModelCommand("T1", "codex gpt-6.2-sol high", "operator reassignment", ""); in.Operation != "reassign" || in.TaskID != "T1" || in.Worker != "codex gpt-6.2-sol high" {
		t.Fatalf("run command = %+v", in)
	}
	if provider, modelName, effort, err := marshal.ParseWorkerSpec("codex gpt-6.2-sol high"); err != nil || provider != "codex" || modelName != "gpt-6.2-sol" || effort != "high" {
		t.Fatalf("worker read back as %q %q %q, %v", provider, modelName, effort, err)
	}

	fixture := newMarshalPopupFixture(t, false, false)
	ws, ctx, service := fixture.w, t.Context(), fixture.service
	m := ws.marshalSession()
	if service.GovernedDrivers == nil {
		service.GovernedDrivers = map[string]driver.Driver{}
	}
	service.GovernedDrivers["claude"] = driver.Governed{Provider: "claude", Run: func(context.Context, driver.Request) ([]marshal.CommandRecord, error) {
		return nil, nil
	}}
	service.WorkerModels = boardWorkerModels
	const runID, taskID = "RUN-plan-proposal", "T1"
	m.grant(runID, "plan")
	run, err := service.Approve(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	ws.setMarshalPanel(newMarshalPanel(runID, "codex", run, "active"))
	if err := service.Escalate(ctx, runID, taskID, marshal.CodeEscalated, "worker rework limit reached"); err != nil {
		t.Fatal(err)
	}

	refused := func(command, want string) {
		t.Helper()
		out, err := ws.ExecuteCommand(ctx, command)
		if err == nil || !strings.Contains(out+" "+err.Error(), want) {
			t.Fatalf("%s = %q, %v; want a refusal naming %q", command, out, err, want)
		}
		task, err := service.Store.GetMarshalTask(ctx, runID, taskID)
		if err != nil || task.Value.Worker != "codex" || task.Value.State != marshal.Escalated || task.Value.WorkerChoice != nil {
			t.Fatalf("%s changed the task: %+v, %v", command, task.Value, err)
		}
	}
	const usage = "usage: /marshal reassign <task> <provider> [model] [effort]"
	refused("/marshal reassign "+taskID, usage)
	refused("/marshal reassign "+taskID+" claude opus high more", usage)
	refused("/marshal reassign "+taskID+" claude sonnet-9 high", "it offers: sonnet-5.5, opus")
	refused("/marshal reassign "+taskID+" claude opus extreme", "it knows: low, medium, high")
	// The fixture's task is governed by its approved plan, which sets its
	// model: a named model is refused there with the reason. A native task
	// takes it (TestReassignByOperatorSetsProviderModelAndEffort, package app).
	refused("/marshal reassign "+taskID+" claude opus high", "name the worker alone")
}

// The Marshal's reassign proposal may name the model and the effort; the
// command the owner confirms carries them, and an effort needs its model.
func TestMarshalProposalReassignNamesModelAndEffort(t *testing.T) {
	for _, tc := range [][2]string{
		{`{"action":"reassign","task_id":"T.1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high"}`, "/marshal reassign T.1 codex gpt-6.2-sol high"},
		{`{"action":"reassign","task_id":"T.1","target_worker":"agy","model":"gemini-4-neon"}`, "/marshal reassign T.1 agy gemini-4-neon"},
		{`{"action":"reassign","task_id":"T.1","target_worker":"claude"}`, "/marshal reassign T.1 claude"},
	} {
		line, command := "MARSHAL_PROPOSAL "+tc[0], tc[1]
		p, err := parseMarshalProposal(line)
		if err != nil {
			t.Fatalf("parse %s: %v", line, err)
		}
		if p.action != "reassign" || p.command() != command {
			t.Fatalf("%s reads as %q %q, want %q", line, p.action, p.command(), command)
		}
	}
	p, err := parseMarshalProposal(`MARSHAL_PROPOSAL {"action":"reassign","task_id":"T.1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high"}`)
	if err != nil || p.reassignWorker() != "codex gpt-6.2-sol high" {
		t.Fatalf("reassign worker = %q, %v", p.reassignWorker(), err)
	}
	for _, invalid := range []string{
		`MARSHAL_PROPOSAL {"action":"reassign","task_id":"T.1","target_worker":"codex","effort":"high"}`,
		`MARSHAL_PROPOSAL {"action":"reassign","task_id":"T.1","target_worker":"codex","model":""}`,
		`MARSHAL_PROPOSAL {"action":"reassign","task_id":"T.1","target_worker":"codex","model":"gpt-6.2-sol high"}`,
		`MARSHAL_PROPOSAL {"action":"reassign","task_id":"T.1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high","extra":"x"}`,
	} {
		if _, err := parseMarshalProposal(invalid); err == nil {
			t.Errorf("accepted invalid proposal: %s", invalid)
		}
	}
}
