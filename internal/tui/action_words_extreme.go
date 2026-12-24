//go:build !governed

package tui

import (
	"encoding/json"
)

// The answers of Marshal's own tools go to the Marshal, which passes them on to the
// owner. So they name buttons too.

// toldReceipt puts buttons in the sentences of a receipt. Any other answer stays.
func toldReceipt(out json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(out, &fields) != nil {
		return out
	}
	changed := false
	var reason string
	if json.Unmarshal(fields["reason"], &reason) == nil && reason != "" {
		if told := toldWays(reason); told != reason {
			fields["reason"], _ = json.Marshal(told)
			changed = true
		}
	}
	var next []string
	if json.Unmarshal(fields["nextCommands"], &next) == nil && len(next) > 0 {
		for i, command := range next {
			next[i], _ = plainWays(command)
		}
		fields["nextCommands"], _ = json.Marshal(next)
		changed = true
	}
	if !changed {
		return out
	}
	told, err := json.Marshal(fields)
	if err != nil {
		return out
	}
	return told
}

// toldError is an error in the words the Marshal is told.
type toldError struct {
	text string
	err  error
}

func (e toldError) Error() string { return e.text }
func (e toldError) Unwrap() error { return e.err }

func toldRefusal(err error) error {
	if err == nil {
		return nil
	}
	if text, _ := plainWays(err.Error()); text != err.Error() {
		return toldError{text, err}
	}
	return err
}
