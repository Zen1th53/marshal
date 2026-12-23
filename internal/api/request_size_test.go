package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// A request body may have exactly the limit. One byte more is refused with the
// limit in the answer, also when the bytes over it are only blanks.
func TestDecodeRequestSizeLimit(t *testing.T) {
	const frame = len(`{"name":""}`)
	named := func(size int) string { return `{"name":"` + strings.Repeat("x", size-frame) + `"}` }
	for name, c := range map[string]struct {
		body    string
		refused bool
	}{
		"exactly the limit":             {body: named(maxRequestBody)},
		"one byte over":                 {body: named(maxRequestBody + 1), refused: true},
		"small with blanks up to it":    {body: named(100) + strings.Repeat(" ", maxRequestBody-100)},
		"small with blanks over it":     {body: named(100) + strings.Repeat(" ", maxRequestBody), refused: true},
		"small with one blank too many": {body: named(100) + strings.Repeat("\n", maxRequestBody-99), refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			var got struct {
				Name string `json:"name"`
			}
			err := decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body)), &got)
			if c.refused {
				if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "at most 1 MiB") {
					t.Fatalf("%d bytes: %v", len(c.body), err)
				}
				return
			}
			if err != nil || !strings.HasPrefix(c.body, `{"name":"`+got.Name+`"}`) || got.Name == "" {
				t.Fatalf("%d bytes: name of %d, %v", len(c.body), len(got.Name), err)
			}
		})
	}
}

// The longest text of a conversation arrives unchanged. JSON may write < > & as
// six bytes each; a request that grows over the limit so is refused with the
// limit named, and never cut.
func TestSessionCommandWithMarkupAtTheTextLimit(t *testing.T) {
	text := strings.Repeat("<a>&", control.MaxSessionText/4)
	plain := func(v any) json.RawMessage {
		var b strings.Builder
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(v); err != nil {
			t.Fatal(err)
		}
		return json.RawMessage(b.String())
	}
	for name, op := range map[string]control.SessionOperation{
		"owner command": control.RunProviderCommand{Command: "review", Arguments: text},
		"turn/add":      control.AddToTurn{Turn: "turn-1", Message: "message-1", Text: text},
	} {
		t.Run(name, func(t *testing.T) {
			wire := sessionWire{RequestID: "r", Session: "chat", Operation: op.Name(), Payload: plain(op)}
			got, err := decodeSessionCommand(plain(wire))
			if err != nil {
				t.Fatal(err)
			}
			if got.Operation != op {
				t.Errorf("the text changed on its way: %T", got.Operation)
			}
			wire.Payload = mustJSON(t, op)
			body := mustJSON(t, wire)
			if len(body) <= maxRequestBody {
				t.Fatalf("the escaped request has only %d bytes", len(body))
			}
			got, err = decodeSessionCommand(body)
			if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "at most 1 MiB") || got.Operation != nil {
				t.Errorf("%d bytes: %+v, %v", len(body), got.Operation != nil, err)
			}
		})
	}
}
