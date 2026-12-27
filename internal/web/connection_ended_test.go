package web_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// A connection that ended stands among the ended work only while its branch still waits to be connected.
func TestEndedConnectionGoesWithItsWork(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.run = (id, state, more) => ({id, title: id, engine: "codex", state, button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", branch: "work/" + id, into: "main", ...more});
	  globalThis.job = (id, of, state, failure) => ({id, kind: "join", title: of, run: of, state, failure, engine: "codex", text: "", steps: [], button: {}, started: "2026-01-02T09:05:00Z"});
	  globalThis.ended = () => slot.querySelector(".ct-lanes").textContent.split("Built before")[0];
	  show({work: {ready: true, loaded: true, version: 1, can: {accept: true, joinbranch: true}, functions: [], tasks: [], own: [],
	    runs: [run("Goods", "accepted"), run("Basket", "accepted"), run("Refunds", "finished", {yours: true, join: "main.js calls the refunds", joinID: "join-1"})],
	    jobs: [job("j4", "Basket", "done"), job("j3", "Refunds", "failed", "The parent card does not list the new branch."), job("j2", "Refunds", "failed", "An older reason."), job("j1", "Goods", "failed", "No new call was found in the parent.")]}})`)
	got := b.says(`ended()`, "The parent card does not list the new branch.")
	for _, over := range []string{"No new call was found", "An older reason", "Goods", "Basket"} {
		if strings.Contains(got, over) {
			t.Errorf("%q still stands among the ended work: %s", over, got)
		}
	}
	b.calm()
}

// The reason why an Accept was refused belongs to the version that was refused.
func TestRefusalEndsWithANewConnection(t *testing.T) {
	t.Parallel()
	const why = "The connection no longer fits. Marshal is rebuilding it. Check the new result before choosing Accept."
	var mu sync.Mutex
	run := web.Run{ID: "r1", Task: web.Task{Title: "Refunds"}, State: web.RunFinished, Into: "main", Decision: "first", CanUndoJoin: true}
	set := func(change func(*web.Run)) { mu.Lock(); defer mu.Unlock(); change(&run) }
	needs := newOutside().needs()
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) { mu.Lock(); defer mu.Unlock(); return []web.Run{run}, nil },
		Accept: func(context.Context, string, string, string) (web.Delivery, error) {
			set(func(r *web.Run) { r.Decision, r.Joining, r.CanUndoJoin = "second", true, false })
			return web.Delivery{}, errors.New(why)
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.0.id", "r1")
	p.says(p.do("work", "accept", fields{"id": "r1", "decision": "first"}), "refused", "no longer fits")
	p.shows("places.work.runs.0.joining", true)
	p.shows("places.work.runs.0.refused", why)
	set(func(r *web.Run) { r.Decision, r.Joining, r.CanUndoJoin = "third", false, true })
	p.shows("places.work.runs.0.decision", "third")
	p.shows("places.work.runs.0.refused", "")
}
