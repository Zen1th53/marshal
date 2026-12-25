package engines

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
)

// tells is a report of Claude Code's adapter about a call; an ended one has no input.
func tells(f *fake, id, tool, title, kind, status string, input object) {
	u := object{"toolCallId": id, "status": status, "_meta": object{"claudeCode": object{"toolName": tool}}}
	if title != "" {
		u["title"], u["kind"] = title, kind
	}
	if input != nil {
		u["rawInput"] = input
	}
	if len(input) == 0 && status == "pending" {
		u["name"] = tool
		f.update("tool_call", u)
		return
	}
	f.update("tool_call_update", u)
}

const markdown = "# Create plan.txt\n\n## Change\n- Create `plan.txt` with **one** word.\n\n```\na  # b\n```\n1. Read `a/**/b`."

// A plan is asked about as a plan, line by line, without the place of its file.
func TestPlan(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		var home string
		for _, entry := range f.env {
			if rest, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok {
				home = rest
			}
		}
		file := filepath.Join(home, "plans", "answer-in-the-language.md")
		tells(f, "c1", "Write", "Preparing file…", "edit", "pending", object{})
		tells(f, "c1", "Write", "Write it", "edit", "", object{"file_path": file, "content": markdown})
		tells(f, "c1", "Write", "", "", "completed", nil)
		tells(f, "c2", "ExitPlanMode", "Approve Plan", "switch_mode", "pending", object{})
		call := object{"toolCallId": "c2", "name": "ExitPlanMode", "title": "Approve Plan", "kind": "switch_mode", "rawInput": object{"plan": markdown, "planFilePath": file}}
		f.ask("session/request_permission", object{"toolCall": call, "options": []object{
			{"optionId": "a", "name": "Yes, manually approve edits", "kind": "allow_once"}, {"optionId": "b", "name": "Yes, and use auto mode", "kind": "allow_always"},
			{"optionId": "c", "name": "No, keep planning", "kind": "reject_once"}}})
		tells(f, "c2", "ExitPlanMode", "Exited Plan Mode", "switch_mode", "completed", nil)
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	var q Question
	got := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(one Question) string { q = one; return one.Choices[0].Label })
	same(t, got, "activity started Write down the plan", "activity done Write down the plan", "activity started Ask for a yes to the plan",
		"question Claude Code wants to go on with this plan:\nCreate plan.txt\n\nChange\n• Create plan.txt with one word.\n\na  # b\n1. Read a/**/b. "+
			"Yes, manually approve edits|Yes, and use auto mode|No, keep planning",
		"activity done Ask for a yes to the plan", "finished Claude Code Opus 0 0")
	if q.Plan != markdown {
		t.Errorf("%q", q.Plan)
	}
}

// A step says what it does although another one ended while the engine was still writing
// it, and also when it had to be shown before; no tool has its raw name.
func TestStepsAreNamed(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		tells(f, "s1", "ToolSearch", "ToolSearch", "other", "pending", object{})
		tells(f, "s1", "ToolSearch", "ToolSearch", "other", "", object{"query": "x"})
		tells(f, "c1", "Bash", "Terminal", "execute", "pending", object{})
		tells(f, "s1", "ToolSearch", "", "", "completed", nil) // while c1 is being written
		tells(f, "c1", "Bash", "ls -la", "execute", "", object{"command": "ls -la"})
		tells(f, "c1", "Bash", "", "", "failed", nil)
		tells(f, "c2", "Bash", "Terminal", "execute", "pending", object{})
		f.text("agent_message_chunk", "m1", "Well.") // shows c2 as it is
		tells(f, "c2", "Bash", "make", "execute", "", object{"command": "make"})
		tells(f, "c2", "Bash", "", "", "completed", nil)
		tells(f, "c3", "WebBrowser", "WebBrowser", "other", "pending", object{})
		tells(f, "c3", "WebBrowser", "", "", "completed", nil)
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil),
		"activity started Look for a tool that fits", "activity done Look for a tool that fits",
		"activity started Run ls -la", "activity failed Run ls -la",
		"activity started Run a command", "text Well.", "activity started Run make", "activity done Run make",
		"activity started Web browser", "activity done Web browser", "finished Claude Code Opus 0 0")
}

// The adapter's own request for a command brings what Claude Code says about it.
func TestReasonOfClaude(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		for _, call := range []object{
			{"toolCallId": "c1", "kind": "execute", "name": "Bash", "title": "touch a", "rawInput": object{"command": "touch a", "description": "Create an empty file"}},
			{"toolCallId": "c2", "kind": "fetch", "name": "WebFetch", "title": "Fetch https://example.com", "rawInput": object{"url": "https://example.com", "prompt": "Sum it up"}},
		} {
			f.ask("session/request_permission", object{"toolCall": call, "options": []object{{"optionId": "y", "name": "Yes", "kind": "allow_once"}, {"optionId": "n", "name": "No", "kind": "reject_once"}}})
		}
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	var got []string
	seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(q Question) string { got = append(got, q.Text, q.Reason); return "Yes" })
	same(t, got, "Claude Code wants to run this command:\ntouch a", "Create an empty file",
		"Claude Code wants to do this: Look at https://example.com:\nprompt: Sum it up\nurl: https://example.com", "")
}

// The facts name the model that has answered, not "Default".
func TestModelThatAnswers(t *testing.T) {
	ran := ""
	h, f := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		if ran != "" {
			f.update("usage_update", object{"used": 5, "size": 100, "_meta": object{"_claude/model": ran}})
		}
		return object{"stopReason": "end_turn"}
	})
	f.model = "default"
	models := []object{{"value": "default", "name": "Default (recommended)", "description": "Opus 5.6"},
		{"value": "sonnet", "name": "Sonnet 5.6", "description": "Sonnet 5.6 · For simpler tasks"}}
	f.models = models
	s, failed := h.OpenTelling(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), Model: "default"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	facts := h.find(s).talk.Facts
	if now := facts(); now.Model != "Opus 5.6" || now.ModelID != "default" {
		t.Errorf("before an answer: %+v", now)
	}
	for _, c := range [][3]string{{"", "Opus 5.6", "default"}, {"claude-sonnet-5-6", "Sonnet 5.6", "sonnet"}, {"claude-haiku-4-5-20251001", "Haiku 4.5", "default"}} {
		ran = c[0]
		for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
			if e.Finished.Model != c[1] || facts().ModelID != c[2] {
				t.Errorf("%q: %+v, %+v", ran, e.Finished, facts())
			}
		}
	}
	anew(h, "claude", func(f *fake) { f.models = models })
	list, failed := h.ModelsOf(context.Background(), "claude", "")
	if failed != nil || !list.Read || list.List[0].Name != "Default (recommended)" || list.List[0].Runs != "Opus 5.6" || list.List[1].Runs != "Sonnet 5.6" {
		t.Errorf("%+v, %+v", failed, list)
	}
}

// While the adapter is being installed and the models are read, the list says so.
func TestDoing(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	installing, goOn := make(chan struct{}), make(chan struct{})
	prepare := h.reach.prepare
	h.reach.prepare = func(ctx context.Context, engine, without string, say func(string)) (*adapters.Launch, error) {
		say("Installing what Claude Code needs.")
		close(installing)
		<-goOn
		return prepare(ctx, engine, without, say)
	}
	now := func() Engine {
		all := h.Engines()
		return all[slices.IndexFunc(all, func(e Engine) bool { return e.Name == "claude" })]
	}
	if e := now(); e.Doing != "" || e.Models.Read {
		t.Errorf("before: %+v", e)
	}
	done := make(chan *Failure)
	go func() { _, failed := h.ModelsOf(context.Background(), "claude", ""); done <- failed }()
	select {
	case <-installing:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was installed")
	}
	if e := now(); e.Doing != "Installing what Claude Code needs." || e.Models.Read {
		t.Errorf("during: %+v", e)
	}
	close(goOn)
	if failed := <-done; failed != nil {
		t.Fatal(failed.Text)
	}
	if e := now(); e.Doing != "" || !e.Models.Read || len(e.Models.List) == 0 {
		t.Errorf("after: %+v", e)
	}
}

// Claude Code is told to add no line about itself to commits and pull requests, however
// its session is opened.
func TestUnsigned(t *testing.T) {
	for _, order := range []Order{{}, {Effort: "high"}, {Resume: "e1"}, {Resume: "e1", Copy: true}, {Advises: true}} {
		h, f := headWith(t, "claude", nil)
		order.Engine, order.Folder = "claude", t.TempDir()
		if _, failed := h.OpenTelling(t.Context(), order, nil); failed != nil {
			t.Fatal(failed.Text)
		}
		got := f.opened["_meta"].(object)["claudeCode"].(object)["options"].(object)["settings"]
		if want := (object{"attribution": object{"commit": "", "pr": "", "sessionUrl": false}}); !reflect.DeepEqual(got, want) {
			t.Errorf("%+v: %v", order, got)
		}
	}
}
