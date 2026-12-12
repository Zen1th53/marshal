package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Zen1th53/marshal/internal/opencodecli"
)

// buildMarshalTurn is an OpenCode Marshal turn: read-only plan agent, the
// Marshal's model (-m, as a worker's run names it) when one is chosen, and
// the argv the installed CLI needs. OpenCode 2.x must run --standalone, or
// it joins a shared background server that ignores this turn's
// configuration, the Marshal MCP server and the model with it.
func buildMarshalTurn(provider, binary, modelName, prompt, schema, session string) ([]string, bool) {
	if provider != "opencode" {
		return nil, false
	}
	args := []string{"run", "--format", "json", "--agent", "plan"}
	if m := strings.TrimSpace(modelName); m != "" {
		args = append(args, "-m", m)
	}
	if session != "" {
		args = append(args, "--session", session)
	}
	args = append(args, prompt+"\nReturn only JSON matching this schema: "+schema)
	if c, ok := marshalOpenCodeContract(binary); ok {
		args = c.RunArgs(args)
	}
	return args, true
}

// marshalOpenCodeContract observes the installed OpenCode CLI; tests replace
// it. When it cannot be observed the 1.x argv is kept.
var marshalOpenCodeContract = func(binary string) (opencodecli.Contract, bool) {
	path, err := exec.LookPath(binary)
	if err != nil {
		return opencodecli.Contract{}, false
	}
	c, err := opencodecli.ProbeContract(context.Background(), path)
	return c, err == nil
}

func buildMarshalOutput(provider string, data []byte) ([]byte, string, bool, error) {
	if provider != "opencode" {
		return nil, "", false, nil
	}
	var session, output string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var event struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionID"`
			Part      struct {
				Text string `json:"text"`
			} `json:"part"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, "", true, err
		}
		if event.SessionID != "" {
			session = event.SessionID
		}
		if event.Type == "text" {
			output += event.Part.Text
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, "", true, err
	}
	if output == "" {
		return nil, "", true, fmt.Errorf("opencode produced no structured Marshal output")
	}
	return []byte(output), session, true, nil
}
