//go:build governed

package codexrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// CodeMethodNotFound is the answer to a request this client does not handle.
const CodeMethodNotFound = -32601

// codeInvalidRequest is Codex's answer to a request it does not know or allow.
const codeInvalidRequest = -32600

// errorTextLimit bounds server text inside an error string. The full text
// stays in the error's fields.
const errorTextLimit = 300

// Message is one thing the server sent by itself. Its content is written by
// the provider and is not trusted: sanitise it before showing it.
type Message struct {
	Method string
	Params json.RawMessage
	// ThreadID and TurnID say what the message is about; they are empty when
	// the server does not say.
	ThreadID string
	TurnID   string
	// Request is set when the server waits for an answer, and nil for an event.
	Request *ServerRequest

	run  func() // Marshal's own work that has to keep the order of the stream
	size int    // bytes charged while the message waits
}

// Error is the server's own refusal of a request.
type Error struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("Codex refused the request (%d): %s", e.Code, chattransport.OneLine(e.Message, errorTextLimit))
}

// TurnError is why a turn failed, as an "error" or "turn/completed" event
// reports it.
type TurnError struct {
	Message string `json:"message"`
	// Info is Codex's own classification: a name, or an object with details.
	Info json.RawMessage `json:"codexErrorInfo"`
}

func (e *TurnError) Error() string {
	return "Codex turn failed: " + chattransport.OneLine(e.Message, errorTextLimit)
}

// SignInFailure reports whether Codex itself said that its sign-in was not
// accepted. Only the classification inside a server error counts. Free text
// does not: Codex also logs a "401 Unauthorized" of a plugin or a tool server,
// which says nothing about the owner's sign-in.
func SignInFailure(err error) bool {
	var turn *TurnError
	if errors.As(err, &turn) && unauthorized(turn.Info) {
		return true
	}
	var refused *Error
	if !errors.As(err, &refused) {
		return false
	}
	var data struct {
		Info json.RawMessage `json:"codexErrorInfo"`
	}
	return json.Unmarshal(refused.Data, &data) == nil && unauthorized(data.Info)
}

func unauthorized(info json.RawMessage) bool {
	var name string
	if json.Unmarshal(info, &name) == nil {
		return name == "unauthorized"
	}
	var details map[string]json.RawMessage
	if json.Unmarshal(info, &details) != nil {
		return false
	}
	for _, raw := range details {
		var detail struct {
			Status int `json:"httpStatusCode"`
		}
		if json.Unmarshal(raw, &detail) == nil && detail.Status == http.StatusUnauthorized {
			return true
		}
	}
	return false
}

// outgoing is a request or a notification. The protocol has no "jsonrpc" field.
type outgoing struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// answer is a reply to a server request. ID is the server's own bytes.
type answer struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// incoming is one parsed line. Exactly one of its three forms is valid:
// a method (an event, or a request when it has an ID), a result, or an error.
type incoming struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

func parseFrame(line []byte) (incoming, error) {
	var in incoming
	if err := json.Unmarshal(line, &in); err != nil {
		return in, errors.New("a line is not a JSON message")
	}
	if in.Method != "" {
		if in.Result != nil || in.Error != nil {
			return in, errors.New("a message is both a request and a reply")
		}
		if in.ID != nil && !validID(in.ID) {
			return in, errors.New("a request has an invalid id")
		}
		return in, nil
	}
	if in.Error != nil && isNull(in.Result) {
		in.Result = nil
	}
	if (in.Result == nil) == (in.Error == nil) {
		return in, errors.New("a message is neither a request nor a reply")
	}
	return in, nil
}

// maxID bounds the id of a server request, which is kept until its answer.
const maxID = 256

func validID(id json.RawMessage) bool {
	if len(id) > maxID {
		return false
	}
	if id[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(raw, []byte("null")) }

// scope reads which thread and turn the parameters name. Most messages name
// them directly, "thread/started" and the turn events carry the whole object,
// and the older approval requests call the thread a conversation.
func scope(params json.RawMessage) (thread, turn string) {
	var p struct {
		ThreadID       string `json:"threadId"`
		ConversationID string `json:"conversationId"`
		TurnID         string `json:"turnId"`
		Thread         struct {
			ID string `json:"id"`
		} `json:"thread"`
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	// A field of another type is only left empty.
	_ = json.Unmarshal(params, &p)
	return firstOf(p.ThreadID, p.Thread.ID, p.ConversationID), firstOf(p.TurnID, p.Turn.ID)
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
