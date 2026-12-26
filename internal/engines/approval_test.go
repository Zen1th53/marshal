package engines

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const agyPlan = "## Goal\nCreate [plan.txt](file:///p/demo/plan.txt).\n"

// writes plays the writing of a file in the form of Antigravity.
func writes(f *fake, id, path, tool string, input object) {
	input["Path"] = path
	one := object{"toolCallId": id, "name": tool, "kind": "edit", "title": "File " + path, "status": "in_progress", "rawInput": input}
	f.update("tool_call", one)
	one["status"] = "completed"
	f.update("tool_call_update", one)
}

func ownFolder() string {
	return filepath.Join(os.Getenv("HOME"), ".gemini", "antigravity-cli", "brain", "a57")
}

func feedback(wanted bool) object { return object{"RequestFeedback": wanted, "UserFacing": true} }

func saysPlan(f *fake, file string) object {
	for _, piece := range []string{"I have created the plan at [implementation", "_plan.md](file://" + file + "). It has one step. Please review it (you can use `/art", "ifact`) and reply to approve so I can proceed."} {
		f.text("agent_message_chunk", "m1", piece)
	}
	return object{"stopReason": "end_turn", "usage": object{"inputTokens": 5, "outputTokens": 2}}
}

// A plan that Antigravity writes into a file of its own is asked about with buttons. A no
// ends the reply, and the next message changes the plan; after the yes the same reply goes on.
func TestPlanInAFile(t *testing.T) {
	h, f := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		file := filepath.Join(ownFolder(), "implementation_plan.md")
		switch len(f.told) {
		case 1:
			writes(f, "c1", file, "write_file", object{"Content": agyPlan, "ArtifactMetadata": feedback(true)})
		case 2: // only a part of the file is in the call
			_ = os.MkdirAll(filepath.Dir(file), 0o700)
			_ = os.WriteFile(file, []byte(agyPlan+"Then test it.\n"), 0o600)
			writes(f, "c2", file, "edit_file", object{"Target": "x", "Replacement": "y", "ArtifactMetadata": feedback(true)})
		default:
			writes(f, "c3", "/p/demo/plan.txt", "write_file", object{"Content": "hi"})
			writes(f, "c4", filepath.Join(ownFolder(), "walkthrough.md"), "write_file", object{"Content": "Made it.", "ArtifactMetadata": feedback(false)})
			f.text("agent_message_chunk", "m9", "Done. Reply to approve more.")
			return object{"stopReason": "end_turn"}
		}
		return saysPlan(f, file)
	})
	s := start(t, h, "antigravity")
	var got, plans, changes []string
	hear := func(e Event) {
		switch e.Kind {
		case KindText:
			got = append(got, "text "+e.Text)
		case KindActivity:
			if got = append(got, string(e.Activity.State)+" "+e.Activity.Title); e.Activity.Change != "" {
				changes = append(changes, e.Activity.Change)
			}
		case KindQuestion:
			got = append(got, e.Question.Text+" "+e.Question.Choices[0].Label+"|"+e.Question.Choices[1].Label)
			plans = append(plans, e.Question.Plan)
			choice := e.Question.Choices[1]
			if len(plans) == 2 {
				choice = e.Question.Choices[0]
			}
			if choice.No != (len(plans) == 1) {
				t.Errorf("%+v", choice)
			}
			if failed := h.Answer(s, e.Question.ID, choice.ID); failed != nil {
				t.Fatal(failed.Text)
			}
		case KindFinished:
			if got = append(got, "finished"); e.Finished.TokensIn != 5 {
				t.Errorf("%d tokens", e.Finished.TokensIn)
			}
		case KindFailed:
			t.Fatal(e.Failed.Text)
		}
	}
	for _, text := range []string{"Go.", "Test it too."} {
		for e := range h.Send(context.Background(), s, Message{Text: text}) {
			hear(e)
		}
	}
	const asks = "Antigravity wants to go on with this plan:\nGoal\nCreate plan.txt."
	same(t, got, "started Write down the plan", "done Write down the plan", "text It has one step.", asks+" Approve|Change it", "finished",
		"started Write down the plan", "done Write down the plan", "text It has one step.", asks+"\nThen test it. Approve|Change it",
		"started Change /p/demo/plan.txt", "done Change /p/demo/plan.txt", "started Write a note of its own", "done Write a note of its own",
		"text \n\nDone. Reply to approve more.", "finished")
	same(t, plans, "## Goal\nCreate plan.txt.", "## Goal\nCreate plan.txt.\nThen test it.")
	same(t, changes, "+ hi", "+ Made it.")
	if len(f.told) != 3 || f.told[1] != "Test it too." || !strings.Contains(f.told[2], "approves it") {
		t.Errorf("%q", f.told)
	}
}

// A no ends the reply, and so does a stop, at once: the engine is idle then.
func TestPlanIsLeft(t *testing.T) {
	for _, stop := range []bool{false, true} {
		h, f := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
			file := filepath.Join(ownFolder(), "implementation_plan.md")
			writes(f, "c1", file, "write_file", object{"Content": agyPlan, "ArtifactMetadata": feedback(true)})
			return saysPlan(f, file)
		})
		s := start(t, h, "antigravity")
		began, last := time.Now(), Event{}
		for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
			if last = e; e.Kind != KindQuestion {
				continue
			}
			if stop {
				h.Cancel(s)
			} else if failed := h.Answer(s, e.Question.ID, e.Question.Choices[1].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
		if stop && (!last.Failed.Stopped || last.Failed.TokensIn != 5 || last.Failed.TokensOut != 2) || !stop && last.Kind != KindFinished {
			t.Errorf("stop %v: %+v", stop, last)
		}
		if len(f.told) != 1 || !h.Alive(s) || time.Since(began) > 5*time.Second {
			t.Errorf("stop %v: %q after %s", stop, f.told, time.Since(began))
		}
	}
}

// An engine that did not wait for a yes is not asked about its plan afterwards.
func TestPlanAlreadyDone(t *testing.T) {
	h, _ := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		writes(f, "c1", filepath.Join(ownFolder(), "implementation_plan.md"), "write_file", object{"Content": agyPlan, "ArtifactMetadata": feedback(true)})
		writes(f, "c2", "/p/a.txt", "write_file", object{"Content": "a"})
		f.text("agent_message_chunk", "m1", "Made.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "antigravity")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil), "activity started Write down the plan", "activity done Write down the plan",
		"activity started Change /p/a.txt", "activity done Change /p/a.txt", "text Made.", "finished Antigravity Gemini Pro 0 0")
}

// An engine without limits to tell is no fault, also when only a conversation was open.
func TestTellsNoLimits(t *testing.T) {
	h, _ := headWith(t, "antigravity", nil)
	start(t, h, "antigravity")
	h.Limits(context.Background())
	if a := of(h, "antigravity")[0]; a.NoLimits != "Antigravity does not report remaining limits over ACP." || !a.TellsNone {
		t.Errorf("%+v", a)
	}
}
