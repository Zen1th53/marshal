// Package cliagent is the stand-in of an ACP adapter for tests that have a script
// in the place of Claude Code or Codex. For each message it runs that script with
// the command line that the provider's own program would get for the work, and
// tells the script's output over the protocol.
//
// A test binary calls Main first of all. The adapter it then hands out is the
// test binary itself, with the variables of Environment.
package cliagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const (
	faceEnv   = "SYNTHETIC_CLI_ADAPTER"
	modelsEnv = "SYNTHETIC_CLI_MODELS" // more models, with commas
)

// known are the models that the tests of Marshal name.
var known = []string{"selected", "default-model", "account-model", "gpt-6.2-sol", "gpt-5.6-terra", "gpt-test", "gpt-6.2-astra", "gpt-6-astra", "gpt-5.3-codex-spark", "gpt-4o", "gpt-9", "gpt-6.3-astra", "gpt-6.2-mini", "gpt-6.2",
	"gpt-6.1-sol", "gpt-x", "gpt-5-mini", "o3-mini", "gpt-6.2-terra", "gpt-6-sol", "gpt-5.3-codex", "gpt-5.1-codex-max", "gpt-5",
	"claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-4-6", "claude-opus-5-6", "claude-opus-4-5"}

// Environment is what the adapter's process needs besides that of the launch.
func Environment(provider, cli string, models ...string) []string {
	program := map[string]string{"claude": "CLAUDE_CODE_EXECUTABLE", "codex": "CODEX_PATH"}[provider]
	return []string{faceEnv + "=" + provider, program + "=" + cli, modelsEnv + "=" + strings.Join(models, ",")}
}

// Main ends the process as the adapter when it was started as one.
func Main() {
	if face := os.Getenv(faceEnv); face != "" {
		os.Exit(run(face))
	}
}

func run(face string) int {
	c := cli{face: face, program: os.Getenv(map[string]string{"claude": "CLAUDE_CODE_EXECUTABLE", "codex": "CODEX_PATH"}[face])}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name != faceEnv && name != modelsEnv && name != "CODEX_PATH" && name != "CLAUDE_CODE_EXECUTABLE" && name != "CODEX_CONFIG" && name != "INITIAL_AGENT_MODE" {
			c.env = append(c.env, entry)
		}
	}
	return acptest.Agent{Face: face, Args: os.Args[1:], Env: os.Environ(), Knows: true, Mark: fmt.Sprintf("%d-", os.Getpid()), Reply: c.reply,
		Models: append(strings.FieldsFunc(os.Getenv(modelsEnv), func(r rune) bool { return r == ',' }), known...)}.
		Run(context.Background(), os.Stdin, os.Stdout, os.Stderr)
}

type cli struct {
	face, program string
	env           []string
}

// formMark stands before the schema that a prompt ends with.
const formMark = "\n\nYour final reply is read by a program."

func (c cli) reply(ctx context.Context, m acptest.Message) acptest.Turn {
	prompt, schema := m.Text, ""
	if at := strings.LastIndex(prompt, formMark); at >= 0 {
		if _, form, ok := strings.Cut(prompt[at:], "Schema:\n"); ok {
			prompt, schema = prompt[:at], form
		}
	}
	var args []string
	var file string
	if schema != "" && c.face == "codex" {
		f, err := os.CreateTemp("", "stand-in-schema-*.json")
		if err != nil {
			return failure(err.Error())
		}
		file = f.Name()
		defer os.Remove(file)
		_, _ = f.WriteString(schema)
		_ = f.Close()
	}
	again := m.Continued || m.Turn > 1
	stdin := ""
	if c.face == "codex" {
		args, stdin = c.codex(m, prompt, file, again)
	} else {
		args = c.claude(m, prompt, schema, again)
	}
	cmd := exec.CommandContext(ctx, c.program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = m.Dir, c.env, 2*time.Second
	cmd.Stdin = strings.NewReader(stdin)
	var out, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if c.face == "codex" {
		return codexTurn(out.String(), diagnostics.String(), err)
	}
	return claudeTurn(out.String(), diagnostics.String(), err)
}

func (c cli) codex(m acptest.Message, prompt, schema string, again bool) (args []string, stdin string) {
	args = []string{"exec"}
	if again {
		args = append(args, "resume")
	}
	if m.Mode != "read-only" {
		args = append(args, "--json", "-C", m.Dir, "--sandbox", m.Mode)
		if m.Chosen {
			args = append(args, "--model", m.Model)
		}
		return append(args, prompt), ""
	}
	if m.Chosen {
		args = append(args, "-m", m.Model)
	}
	args = append(args, "--json")
	if again {
		args = append(args, "-c", `sandbox_mode="read-only"`)
	} else {
		args = append(args, "-s", "read-only")
	}
	if schema != "" {
		args = append(args, "--output-schema", schema)
	}
	if again {
		args = append(args, m.Session)
	}
	return append(args, "-"), prompt
}

func (c cli) claude(m acptest.Message, prompt, schema string, again bool) []string {
	var args []string
	if schema != "" {
		args = []string{"-p", prompt, "--output-format", "json", "--json-schema", schema, "--restricted", "--strict-mcp-config"}
	} else {
		args = []string{"-p", prompt, "--output-format", "stream-json", "--verbose", "--permission-mode", m.Mode}
	}
	if m.Chosen {
		args = append(args, "--model", m.Model)
	}
	if again {
		args = append(args, "--resume", m.Session)
	}
	return args
}

func failure(text string) acptest.Turn {
	return acptest.Turn{Steps: []acptest.Step{{Error: &acptest.Error{Code: -32603, Message: text}}}}
}

func ended(out, diagnostics string, err error) string {
	return strings.TrimSpace(strings.Join([]string{strings.TrimSpace(diagnostics), strings.TrimSpace(out), err.Error()}, "\n"))
}

type object = map[string]any

func claudeSays(message object) acptest.Step {
	return acptest.Step{Send: object{"method": "_claude/sdkMessage", "params": object{"sessionId": "{session}", "message": message}}}
}

func claudeTurn(out, diagnostics string, err error) (t acptest.Turn) {
	result := false
	for _, line := range strings.Split(out, "\n") {
		var message object
		if json.Unmarshal([]byte(line), &message) != nil {
			continue
		}
		kind, _ := message["type"].(string)
		if kind == "" {
			kind, message["type"] = "result", "result"
		}
		if kind != "result" {
			t.Steps = append(t.Steps, claudeSays(message))
			continue
		}
		result = true
		if form, ok := message["structured_output"]; ok {
			raw, _ := json.Marshal(form)
			message["result"] = string(raw)
		}
		if _, ok := message["is_error"]; !ok {
			message["is_error"] = false
		}
		if text, _ := message["result"].(string); text != "" {
			t.Steps = append(t.Steps, acptest.Step{Say: text})
		}
		t.Steps = append(t.Steps, claudeSays(message))
	}
	if err != nil && !result {
		return failure(ended(out, diagnostics, err))
	}
	if !result {
		text := strings.TrimSpace(out)
		if text != "" {
			t.Steps = append(t.Steps, acptest.Step{Say: text})
		}
		t.Steps = append(t.Steps, claudeSays(object{"type": "result", "subtype": "success", "is_error": false, "result": text}))
	}
	t.Steps = append(t.Steps, claudeSays(object{"type": "system", "subtype": "session_state_changed", "state": "idle"}))
	return t
}

func codexTurn(out, diagnostics string, err error) (t acptest.Turn) {
	var said bool
	for _, line := range strings.Split(out, "\n") {
		var event struct {
			Type    string
			Message string
			Error   struct{ Message string }
			Item    struct {
				Type, Text, Command string
				Output              string `json:"aggregated_output"`
				Exit                *int   `json:"exit_code"`
				Items               []struct {
					Text      string
					Completed bool
				}
			}
			Usage *struct {
				Input  int64 `json:"input_tokens"`
				Output int64 `json:"output_tokens"`
				Cached int64 `json:"cached_input_tokens"`
			}
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch {
		case event.Type == "item.completed" && event.Item.Type == "agent_message" && event.Item.Text != "":
			said = true
			t.Steps = append(t.Steps, acptest.Step{Say: event.Item.Text})
		case event.Type == "item.completed" && event.Item.Type == "command_execution":
			t.Steps = append(t.Steps, acptest.Step{Tool: &acptest.Tool{Name: "Bash", Input: object{"command": event.Item.Command}, Output: event.Item.Output, Fails: event.Item.Exit != nil && *event.Item.Exit != 0}})
		case event.Item.Type == "todo_list":
			var plan []acptest.Task
			for _, i := range event.Item.Items {
				plan = append(plan, acptest.Task{Text: i.Text, State: map[bool]string{true: "completed", false: "pending"}[i.Completed]})
			}
			t.Steps = append(t.Steps, acptest.Step{Plan: plan})
		case event.Type == "turn.completed" && event.Usage != nil:
			t.Usage = &acptest.Usage{Input: event.Usage.Input - event.Usage.Cached, CacheRead: event.Usage.Cached, Output: event.Usage.Output}
		case event.Type == "error", event.Type == "turn.failed":
			t.Steps = append(t.Steps, failure(event.Message+event.Error.Message).Steps...)
			return t
		}
	}
	if err != nil {
		t.Steps = append(t.Steps, failure(ended(out, diagnostics, err)).Steps...)
	} else if text := strings.TrimSpace(out); !said && text != "" && !strings.HasPrefix(text, "{") {
		t.Steps = append(t.Steps, acptest.Step{Say: text})
	}
	if t.Usage == nil {
		t.Usage = &acptest.Usage{None: true}
	}
	return t
}
