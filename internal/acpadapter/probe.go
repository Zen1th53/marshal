package acpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

const (
	protocolVersion = 1
	probeTimeout    = time.Minute
)

// probe starts an installed version and asks it the first question of the
// protocol. No session is opened and nothing is sent to a model.
func (m *Manager) probe(ctx context.Context, a Adapter, node, cli, entry string) error {
	ctx, cancel := context.WithTimeout(ctx, m.probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, entry)
	cmd.Dir, cmd.Env, cmd.WaitDelay = m.Dir, m.environment(a.CLIVariable+"="+cli), time.Second

	answer := make(chan error, 1)
	cmd.Stdout = &lines{line: func(line string) {
		var reply struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result struct {
				Version int `json:"protocolVersion"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &reply) != nil || string(reply.ID) != "1" || reply.Method != "" {
			return
		}
		var err error
		if reply.Error != nil {
			err = errors.New(oneLine(reply.Error.Message))
		} else if reply.Result.Version != protocolVersion {
			err = fmt.Errorf("it speaks version %d of the protocol, Marshal version %d", reply.Result.Version, protocolVersion)
		}
		select {
		case answer <- err:
		default:
		}
	}}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	session, err := processgroup.StartSession(cmd, processgroup.SessionOptions{Stdin: stdin})
	if err != nil {
		return err
	}
	defer func() {
		_ = session.Stop()
		<-session.Ended()
	}()
	question, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": protocolVersion,
			"clientCapabilities": map[string]any{
				"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
				"terminal": false,
			},
			"clientInfo": map[string]string{"name": "marshal", "title": "Marshal", "version": m.Version},
		},
	})
	if err != nil {
		return err
	}
	// A failed write means that it has ended, which is seen below.
	_, _ = stdin.Write(append(question, '\n'))
	select {
	case err := <-answer:
		return err
	case <-session.Ended():
		select {
		case err := <-answer: // it answered and ended at once
			return err
		default:
		}
		return errors.New("it ended before it answered")
	case <-ctx.Done():
		return errors.New("it did not answer")
	}
}
