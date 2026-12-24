//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const roleTestSchema = `{"type":"object","additionalProperties":false,"properties":{"head":{"type":"string"},"verdict":{"type":"string","enum":["pass","fail"]},"findings":{"type":"array","items":{"type":"string"}}},"required":["head","verdict","findings"]}`
const roleTestAnswer = `{"head":"abc","verdict":"pass","findings":["one {brace} in words"]}`

type roleTestVerdict struct {
	Head     string   `json:"head"`
	Verdict  string   `json:"verdict"`
	Findings []string `json:"findings"`
}

// roleReply is a turn of the stand-in that ends with this text.
func roleReply(t *testing.T, provider, text string) acptest.Turn {
	t.Helper()
	if provider == "codex" {
		return acptest.Turn{Steps: []acptest.Step{{Think: "I look."}, {Say: text}}}
	}
	return acptest.Turn{Steps: []acptest.Step{{Say: text},
		claudeRaw(map[string]any{"type": "result", "subtype": "success", "is_error": false, "session_id": "claude-session-1", "result": text}),
		claudeRaw(map[string]any{"type": "system", "subtype": "session_state_changed", "state": "idle"})}}
}

func claudeRaw(message map[string]any) acptest.Step {
	return acptest.Step{Send: map[string]any{"method": "_claude/sdkMessage", "params": map[string]any{"sessionId": "{session}", "message": message}}}
}

type roleTestBench struct {
	cli   *MarshalCLI
	agent *acptest.Runner
	ctx   context.Context
}

// newRoleTestBench has the stand-in behind the adapter, and a command line that
// fails when it is asked anything.
func newRoleTestBench(t *testing.T, provider string, s acptest.Scenario) *roleTestBench {
	t.Helper()
	hostTestHome(t)
	dir := t.TempDir()
	binary := filepath.Join(dir, provider)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho direct >> '"+dir+"/direct'\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	b := &roleTestBench{agent: &acptest.Runner{Face: provider, Scenarios: []acptest.Scenario{s}}, cli: &MarshalCLI{Provider: provider, Binary: binary, Dir: dir, roleModel: map[string]string{"claude": "opus", "codex": "gpt-5.5"}[provider]}}
	b.ctx = requiredMarshalTestContext(t, b.cli)
	t.Cleanup(SetACPAdapters(standInAdapters{}))
	roleTurnRunner = b.agent
	t.Cleanup(func() {
		roleTurnRunner = nil
		if raw, err := os.ReadFile(filepath.Join(dir, "direct")); err == nil {
			t.Errorf("the direct call was used: %s", raw)
		}
	})
	return b
}

func (b *roleTestBench) prompts(t *testing.T) (texts []string) {
	t.Helper()
	for _, raw := range b.agent.Params("session/prompt") {
		var in struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || len(in.Prompt) == 0 {
			t.Fatal(string(raw), err)
		}
		texts = append(texts, in.Prompt[0].Text)
	}
	return texts
}

func eachRoleProvider(t *testing.T, run func(t *testing.T, provider string)) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) { run(t, provider) })
	}
}

func TestRoleTurnOverTheAdapter(t *testing.T) {
	for name, tc := range map[string]struct {
		replies []string
		asked   int
		wrong   string
	}{
		"good":                 {[]string{roleTestAnswer}, 1, ""},
		"words around":         {[]string{"Here {it} is:\n```json\n" + roleTestAnswer + "\n```\nThat is all."}, 1, ""},
		"wrong and then right": {[]string{`{"head":"abc","verdict":"maybe","findings":[]}`, roleTestAnswer}, 2, "must be one of"},
		"two and then one":     {[]string{roleTestAnswer + "\n" + strings.Replace(roleTestAnswer, "pass", "fail", 1), roleTestAnswer}, 2, "two different"},
	} {
		t.Run(name, func(t *testing.T) {
			eachRoleProvider(t, func(t *testing.T, provider string) {
				var s acptest.Scenario
				for _, text := range tc.replies {
					s.Turns = append(s.Turns, roleReply(t, provider, text))
				}
				b := newRoleTestBench(t, provider, s)
				var out roleTestVerdict
				if err := b.cli.turn(b.ctx, "the question", roleTestSchema, &out); err != nil {
					t.Fatal(err)
				}
				if out.Head != "abc" || out.Verdict != "pass" || len(out.Findings) != 1 {
					t.Errorf("the answer: %+v", out)
				}
				if b.cli.ConversationID != provider+"-session-1" {
					t.Errorf("the session: %q", b.cli.ConversationID)
				}
				prompts := b.prompts(t)
				if len(prompts) != tc.asked || !strings.HasPrefix(prompts[0], marshalRoleTurnMarker+"the question") || !strings.HasSuffix(prompts[0], roleTestSchema) {
					t.Fatalf("asked %q", prompts)
				}
				if tc.wrong != "" && !strings.Contains(prompts[1], tc.wrong) {
					t.Errorf("the second question does not say what was wrong: %s", prompts[1])
				}
			})
		})
	}
}

func TestRoleTurnNeverRight(t *testing.T) {
	eachRoleProvider(t, func(t *testing.T, provider string) {
		reply := roleReply(t, provider, "I think it passes.")
		b := newRoleTestBench(t, provider, acptest.Scenario{Turns: []acptest.Turn{reply, reply, reply, reply}})
		out := roleTestVerdict{Head: "before"}
		err := b.cli.turn(b.ctx, "the question", roleTestSchema, &out)
		if err == nil || !strings.HasPrefix(err.Error(), "Marshal model JSON: ") || out.Head != "before" {
			t.Errorf("%v, answer %+v", err, out)
		}
		if n := len(b.prompts(t)); n != roleTurnTries {
			t.Errorf("asked %d times", n)
		}
	})
}

// A call cannot change anything: its launch names no tool for it, and what asks
// for a permission is refused.
func TestRoleTurnCannotChangeAnything(t *testing.T) {
	eachRoleProvider(t, func(t *testing.T, provider string) {
		write := acptest.Turn{Steps: []acptest.Step{{Tool: &acptest.Tool{Name: "Bash", Input: map[string]any{"command": "touch x"}, Output: "ran", Ask: true}}}}
		good := roleReply(t, provider, roleTestAnswer)
		s := acptest.Scenario{Turns: []acptest.Turn{write, good}} // a No ends Codex's turn
		if provider == "claude" {
			s.Turns = []acptest.Turn{{Steps: append(write.Steps, good.Steps...)}}
		}
		b := newRoleTestBench(t, provider, s)
		var out roleTestVerdict
		if err := b.cli.turn(b.ctx, "the question", roleTestSchema, &out); err != nil {
			t.Fatal(err)
		}
		for _, e := range b.agent.Journal() {
			if e.Kind == "tool" && strings.Contains(string(e.Data), `"ran":true`) {
				t.Errorf("it ran: %s", e.Data)
			}
			if e.Kind == "turn" && provider == "codex" && !strings.Contains(string(e.Data), `"mode":"read-only"`) {
				t.Errorf("the turn: %s", e.Data)
			}
		}
		if provider == "claude" {
			var in struct {
				Meta struct {
					Claude struct {
						Options struct {
							Tools   []string       `json:"tools"`
							Extra   map[string]any `json:"extraArgs"`
							Sources []string       `json:"settingSources"`
							Strict  bool           `json:"strictMcpConfig"`
						} `json:"options"`
					} `json:"claudeCode"`
				} `json:"_meta"`
			}
			_ = json.Unmarshal(b.agent.Params("session/new")[0], &in)
			o := in.Meta.Claude.Options
			if _, restricted := o.Extra["restricted"]; !restricted || !o.Strict || o.Sources == nil || !slices.Equal(o.Tools, []string{"Read", "Glob", "Grep"}) {
				t.Errorf("the launch: %+v", o)
			}
		}
	})
}

func TestRoleTurnStopsInTheMiddle(t *testing.T) {
	eachRoleProvider(t, func(t *testing.T, provider string) {
		b := newRoleTestBench(t, provider, acptest.Scenario{Turns: []acptest.Turn{{Steps: []acptest.Step{{Say: "I begin."}, {Hold: true}}}}})
		ctx, cancel := context.WithCancel(b.ctx)
		go func() {
			for len(b.agent.Params("session/prompt")) == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}()
		done := make(chan error, 1)
		go func() { done <- b.cli.turn(ctx, "the question", roleTestSchema, new(roleTestVerdict)) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("stopped with %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the stop did not end the call")
		}
	})
}

// A deadline, a used-up limit and a missing sign-in are told apart as with the
// direct call, and none of them is asked again.
func TestRoleTurnFailures(t *testing.T) {
	eachRoleProvider(t, func(t *testing.T, provider string) {
		t.Run("deadline", func(t *testing.T) {
			t.Setenv(marshalRoleTurnTimeoutEnv, "300ms")
			b := newRoleTestBench(t, provider, acptest.Scenario{Turns: []acptest.Turn{{Steps: []acptest.Step{{Hold: true}}}}})
			if err := b.cli.turn(b.ctx, "the question", roleTestSchema, new(roleTestVerdict)); !errors.Is(err, ErrMarshalTurnTimeout) {
				t.Error(err)
			}
		})
		t.Run("limit", func(t *testing.T) {
			b := newRoleTestBench(t, provider, acptest.Scenario{Turns: []acptest.Turn{{Steps: []acptest.Step{{Limit: &acptest.Limit{ResetsIn: acptest.Duration(time.Hour)}}}}}})
			err := b.cli.turn(b.ctx, "the question", roleTestSchema, new(roleTestVerdict))
			if err == nil || providerLimitReason([]byte(err.Error())) == "" || IsMarshalTurnSignInFailure(err) || len(b.prompts(t)) != 1 {
				t.Errorf("%v; asked %d times", err, len(b.prompts(t)))
			}
		})
		t.Run("sign-in", func(t *testing.T) {
			b := newRoleTestBench(t, provider, acptest.Scenario{Account: acptest.Account{SignedOut: true}})
			if err := b.cli.turn(b.ctx, "the question", roleTestSchema, new(roleTestVerdict)); !IsMarshalTurnSignInFailure(err) {
				t.Error(err)
			}
		})
		t.Run("no adapter", func(t *testing.T) {
			b := newRoleTestBench(t, provider, acptest.Scenario{})
			defer SetACPAdapters(standInAdapters{problem: "The adapter needs Node.js 22."})()
			err := b.cli.turn(b.ctx, "the question", roleTestSchema, new(roleTestVerdict))
			var problem *ACPAdapterProblem
			if !errors.As(err, &problem) || !strings.Contains(err.Error(), "needs Node.js 22") {
				t.Error(err)
			}
		})
	})
}

// The next call of a conversation goes on in the same session.
func TestRoleTurnGoesOn(t *testing.T) {
	eachRoleProvider(t, func(t *testing.T, provider string) {
		b := newRoleTestBench(t, provider, acptest.Scenario{Turns: []acptest.Turn{roleReply(t, provider, roleTestAnswer)}})
		for range 2 {
			var out roleTestVerdict
			b.ctx = requiredMarshalTestContext(t, b.cli)
			if err := b.cli.turn(b.ctx, "the question", roleTestSchema, &out); err != nil || out.Verdict != "pass" {
				t.Fatal(out, err)
			}
		}
		if n, more := len(b.agent.Params("session/new")), len(b.agent.Params("session/resume")); n != 1 || more != 1 || b.cli.ConversationID != provider+"-session-1" {
			t.Errorf("%d new, %d continued, session %q", n, more, b.cli.ConversationID)
		}
	})
}

// Every schema of a call can be checked in full, and its words are known.
func TestRoleSchemasCanBeChecked(t *testing.T) {
	var walk func(name string, form map[string]any)
	walk = func(name string, form map[string]any) {
		for word, value := range form {
			if !slices.Contains(formWords, word) {
				t.Errorf("%s uses %q", name, word)
			}
			switch v := value.(type) {
			case []any:
				for _, o := range v {
					if option, ok := o.(map[string]any); ok {
						walk(name, option)
					}
				}
			case map[string]any:
				if word == "properties" {
					for _, field := range v {
						walk(name, field.(map[string]any))
					}
				} else {
					walk(name, v)
				}
			}
		}
	}
	for name, schema := range map[string]string{"draft": marshalDraftSchema, "review": marshalReviewSchema, "verify": marshalVerifySchema, "permission": marshalPermissionSchema,
		"plan": manualPlanSchema, "architecture": marshalArchitectureSchema, "feedback": architectureFeedbackSchema, "required architecture": requiredArchitectureSchema, "required verifier": requiredVerifierSchema} {
		var form map[string]any
		if err := json.Unmarshal([]byte(schema), &form); err != nil {
			t.Fatal(name, err)
		}
		walk(name, form)
	}
	for text, want := range map[string]string{
		`{"head":"a","verdict":"pass"}`:                          `lacks the required field "findings"`,
		`{"head":"a","verdict":"pass","findings":[1]}`:           "findings[0] must be of the type string",
		`{"head":"a","verdict":"pass","findings":[],"more":1}`:   `has the field "more"`,
		`{"head":"a","head":"b","verdict":"pass","findings":[]}`: "duplicate",
		`{"head":"a","verdict":"pass","findings":[`:              "no complete JSON object",
		``: "empty",
	} {
		if _, err := answerIn(text, roleTestSchema); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// One message to an earlier Codex conversation goes over the adapter too.
func TestNativeCodexMessageOverTheAdapter(t *testing.T) {
	b := newRoleTestBench(t, "codex", acptest.Scenario{Turns: []acptest.Turn{roleReply(t, "codex", roleTestAnswer)}})
	r, _ := openTestMemoryService(t)
	var first roleTestVerdict
	if err := b.cli.turn(b.ctx, "the question", roleTestSchema, &first); err != nil {
		t.Fatal(err)
	}
	out, err := r.askNativeCodex(t.Context(), "resume", "codex-session-1", b.cli.Binary, []string{"go on"})
	if err != nil || strings.TrimSpace(out) != roleTestAnswer {
		t.Fatalf("%q, %v", out, err)
	}
	if texts := b.prompts(t); len(texts) != 2 || texts[1] != "go on" {
		t.Errorf("sent: %q", texts)
	}
	for _, tail := range [][]string{nil, {"--yolo"}, {"a", "b"}} {
		if _, err := r.askNativeCodex(t.Context(), "resume", "codex-session-1", b.cli.Binary, tail); err == nil {
			t.Errorf("taken: %q", tail)
		}
	}
}
