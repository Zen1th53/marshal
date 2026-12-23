//go:build linux || darwin

package driver

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// No secret and no e-mail address of a worker's output is in the attempt's
// files, and recovery reads the same result from them as from the exact output.
func TestSavedOutputIsMaskedAndRecoversTheSame(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	escaped := strings.Replace(secret, "g", `\u0067`, 1)
	req := attemptRequest(attemptRepository(t))
	use := `tool --token sesame-value ` + req.Worktree + `/a.go && API_KEY=` + escaped + ` make`
	said := `Used ` + escaped + ` of owner@example.com in ` + req.Worktree + `/a.go.`
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("SYNTHETICkey0123456789abcdefghijklmnopqrstuvwxyz\n", 3) + "-----END RSA PRIVATE KEY-----\n"
	stderr := "reading .env\nDB_PASSWORD=sesame-value\n" + key + "machine example.com\nlogin bob\npassword sesame-value\nfailed for owner@example.com"
	private := []string{secret, secret[4:], escaped, "sesame", "owner@example.com", "SYNTHETICkey"}

	for provider, stream := range map[string]string{
		"claude": `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"` + use + `"}}]}}
{"type":"user","message":{"content":"API_KEY=` + escaped + `\nowner@example.com"}}
{"type":"result","result":"` + said + `","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"` + use + `"}}]}
`,
		"codex": `{"type":"item.completed","item":{"type":"command_execution","command":"` + use + `","aggregated_output":"API_KEY=` + escaped + `\n` + said + `","exit_code":1}}
{"type":"item.completed","item":{"type":"agent_message","text":"` + said + `"}}
{"type":"turn.completed","usage":{"input_tokens":12,"output_tokens":3}}
`,
		"agy": string(fixture(t, "agy-denials.jsonl")) + `
{"event":"result","result":{"response":"` + said + `"}}
`,
		"opencode": `{"type":"step_start","part":{"type":"step-start"}}
{"type":"tool_use","part":{"type":"tool","tool":"bash","state":{"status":"completed","input":{"command":"` + use + `"},"output":"API_KEY=` + escaped + `\nowner@example.com"}}}
{"type":"text","part":{"type":"text","text":"` + said + `"}}
{"type":"step_finish","part":{"type":"step-finish","reason":"stop"}}
`,
	} {
		t.Run(provider, func(t *testing.T) {
			saved := func(mask bool) workerlog.Record {
				dir := filepath.Join(t.TempDir(), "attempt")
				log, err := workerlog.Create(dir, workerlog.Limits{Head: maxStream, Record: maxTerminalRecord, Stderr: maxOutput})
				if err != nil {
					t.Fatal(err)
				}
				a := &attemptRecorder{log: log, stdout: newSavedText(log.Stdout()), stderr: newSavedText(log.Stderr()), report: func() { t.Error("not saved") }}
				out, errOut := a.tee(&bytes.Buffer{}, &bytes.Buffer{})
				if !mask {
					out, errOut = log.Stdout(), log.Stderr()
				}
				for i := 0; i < len(stream); i += 7 { // a value comes in parts
					_, _ = out.Write([]byte(stream[i:min(i+7, len(stream))]))
				}
				for i := 0; i < len(stderr); i += 7 {
					_, _ = errOut.Write([]byte(stderr[i:min(i+7, len(stderr))]))
				}
				a.finish(3)
				record, err := workerlog.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				return record
			}
			exact, masked := saved(false), saved(true)
			if !bytes.Contains(exact.Stderr.Head, []byte("sesame")) {
				t.Fatal("the exact output is not what the worker printed")
			}
			for name, kept := range map[string][]byte{"stdout": masked.Stdout.Head, "stderr": masked.Stderr.Head, "final record": masked.Final} {
				if len(kept) == 0 {
					t.Errorf("%s is empty", name)
				}
				for _, value := range private {
					if bytes.Contains(kept, []byte(value)) {
						t.Errorf("%q is saved in %s: %s", value, name, kept)
					}
				}
			}
			lines := strings.Split(strings.TrimSpace(string(masked.Stdout.Head)), "\n")
			if want := strings.Count(strings.TrimSpace(stream), "\n") + 1; len(lines) != want {
				t.Errorf("%d lines saved, %d printed", len(lines), want)
			}
			for _, line := range lines {
				if line != "" && !json.Valid([]byte(line)) {
					t.Errorf("no JSON any more: %s", line)
				}
			}
			want, got := recoverAttempt(req, provider, exact), recoverAttempt(req, provider, masked)
			// The same JSON can be written with and without this escape.
			for _, reported := range [][]marshal.CommandRecord{want.Reported, got.Reported} {
				for i := range reported {
					reported[i].Command = strings.ReplaceAll(reported[i].Command, `\u0026`, "&")
				}
			}
			if !reflect.DeepEqual(want, got) {
				t.Errorf("recovered\n%+v\nfrom the exact output\n%+v", got, want)
			}
			// OpenCode's stream has no final record, so its end is not known.
			if got.Ended != (provider != "opencode") || !strings.Contains(got.Reply, "./a.go") {
				t.Errorf("recovered = %+v", got)
			}
		})
	}
}

// Plain text of a worker that still runs reaches the disk, and a line that is
// too long is left out without holding the rest.
func TestSavedTextOfARunningWorker(t *testing.T) {
	to := &tailBuffer{}
	s := newSavedText(to)
	kept := func() string {
		to.mu.Lock()
		defer to.mu.Unlock()
		return string(to.data)
	}
	_, _ = s.Write([]byte("ready\nunfinished"))
	waitAttempt(t, "plain text", func() bool { return kept() == "ready\n" })
	_, _ = s.Write(bytes.Repeat([]byte("x"), savedLineMax+1))
	_, _ = s.Write([]byte("x\n{\"after\":1}\n"))
	s.end()
	if want := "ready\n" + savedLineLeftOut + "\n{\"after\":1}\n"; kept() != want {
		t.Errorf("saved %d bytes, want %q", len(kept()), want)
	}
	if n, err := s.Write([]byte("late")); n != 4 || err != nil {
		t.Errorf("a late write gave %d, %v", n, err)
	}
}
