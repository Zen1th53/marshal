//go:build governed

package codexrpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSignInFailureNeedsCodexsOwnClassification(t *testing.T) {
	turn := func(info string) error {
		return &TurnError{Message: "stream error", Info: json.RawMessage(info)}
	}
	refused := func(message, data string) error {
		return &Error{Code: -32600, Message: message, Data: json.RawMessage(data)}
	}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"turn: unauthorized":        {turn(`"unauthorized"`), true},
		"turn: wrapped":             {fmt.Errorf("turn: %w", turn(`"unauthorized"`)), true},
		"turn: http 401":            {turn(`{"responseStreamConnectionFailed":{"httpStatusCode":401}}`), true},
		"turn: http 500":            {turn(`{"responseStreamConnectionFailed":{"httpStatusCode":500}}`), false},
		"turn: no status":           {turn(`{"httpConnectionFailed":{"httpStatusCode":null}}`), false},
		"turn: limit":               {turn(`"usageLimitExceeded"`), false},
		"turn: no classification":   {turn(``), false},
		"turn: null classification": {turn(`null`), false},
		"reply: unauthorized":       {refused("no", `{"codexErrorInfo":"unauthorized"}`), true},
		"reply: only text":          {refused("tool server said 401 Unauthorized", ``), false},
		"reply: other data":         {refused("no", `["unauthorized"]`), false},
		"process text":              {errors.New("exit status 1: 401 Unauthorized"), false},
		"lost":                      {fmt.Errorf("%w: 401 Unauthorized", ErrLost), false},
		"none":                      {nil, false},
	} {
		if got := SignInFailure(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestErrorTextIsBoundedAndPrintable(t *testing.T) {
	long := "\x1b[31mbad\n" + strings.Repeat("x", 10_000)
	for _, err := range []error{&Error{Code: 1, Message: long}, &TurnError{Message: long}} {
		if text := err.Error(); len(text) > 2*errorTextLimit || strings.ContainsAny(text, "\x1b\n") {
			t.Errorf("unsafe error text of %d bytes: %.60q", len(text), text)
		}
	}
}

func TestScopeFindsTheThreadAndTurn(t *testing.T) {
	for params, want := range map[string][2]string{
		`{"threadId":"t","turnId":"u"}`:                   {"t", "u"},
		`{"thread":{"id":"t"}}`:                           {"t", ""},
		`{"threadId":"t","turn":{"id":"u","items":[]}}`:   {"t", "u"},
		`{"conversationId":"t","callId":"c"}`:             {"t", ""},
		`{"threadId":"t","thread":"other","turnId":null}`: {"t", ""},
		`{"rateLimits":{}}`:                               {"", ""},
		`null`:                                            {"", ""},
		``:                                                {"", ""},
	} {
		if thread, turn := scope(json.RawMessage(params)); [2]string{thread, turn} != want {
			t.Errorf("%s: got %q %q, want %q", params, thread, turn, want)
		}
	}
}
