package output

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOutput(t *testing.T) {
	raw := func(text string) json.RawMessage { return json.RawMessage(text) }
	var o Output // of Codex: piece by piece
	o.Take(nil, nil, raw(`{"terminal_output_delta":{"data":"\u001b[31mFAIL\u001b[0m a\r\n10%\r"}}`))
	o.Take(nil, nil, raw(`{"terminal_output_delta":{"data":"100%\nend\n"}}`))
	o.Take(nil, raw(`{"exit_code":2}`), raw(`{"terminal_exit":{"exit_code":2}}`))
	if text, cut := o.Text(); text != "FAIL a\n100%\nend" || cut || o.Why() != "It ended with exit code 2." {
		t.Errorf("%q, %v, %q", text, cut, o.Why())
	}
	o = Output{} // of Claude Code: a block of code
	o.Take([]string{"```console\none\ntwo\n```"}, raw(`"one"`), nil)
	if text, _ := o.Text(); text != "one\ntwo" || o.Why() != "" {
		t.Errorf("%q", text)
	}
	o = Output{} // of Antigravity
	o.Take(nil, raw(`{"output":"three"}`), nil)
	if text, _ := o.Text(); text != "three" {
		t.Errorf("%q", text)
	}
	o = Output{}
	for range 40 {
		data, _ := json.Marshal(map[string]any{"terminal_output_delta": map[string]string{"data": strings.Repeat("é", 2000) + "\n"}})
		o.Take(nil, nil, data)
	}
	if text, cut := o.Text(); !cut || len(text) > Most || !strings.HasPrefix(text, "é") || !strings.HasSuffix(text, "é") {
		t.Errorf("%d bytes, %v", len(text), cut)
	}
}
