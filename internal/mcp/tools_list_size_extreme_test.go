//go:build !governed

package mcp

import (
	"context"
	"encoding/json"
)

// Before shortening: 24720 bytes (wire) / 24686 bytes (result). Shortened
// prose reached 14586 bytes; the typed proposal and contract schemas of the
// two submit tools then add about 6.1 KB, so the cap is that size plus a
// small margin. Connection details, lifecycle data and the contract-read
// cursor add 883 schema bytes. The Manual chat order and stage actions add
// about 640 schema bytes. The memory kind enum and the stated memory size
// limits on the two memory submit tools add 329 more, plus a small margin.
// Worker choice and check editing add 69 bytes after shortening the proposal
// submission description. The amend-checks update brings the measured wire
// size to 23226 bytes, 213 above the previous cap. A reviewer named on a
// Manual review stage adds 160: the stage's provider field (83) and the
// dependent schema that limits it to review (77), measured as the growth of
// the published proposal schema. One branch per action, each with a const tag,
// and the example in the submit description add 689 more (633 and 56). The
// stage web and its words in the submit description add 43.
const (
	marshalToolsListBeforeBytes = 24720
	marshalToolsListMaxBytes    = 20900 + 883 + 700 + 329 + 64 + 68 + 69 + 213 + 160 + 689 + 43
)

func marshalToolsListServer() *Server {
	s := NewExtremeServer(nil, "marshal", "")
	s.proposalCall = func(context.Context, string, json.RawMessage) (json.RawMessage, error) { return nil, nil }
	s.ConfigureChatPermission(func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil })
	return s
}
