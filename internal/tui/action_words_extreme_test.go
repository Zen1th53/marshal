//go:build linux && !governed

package tui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The answers of the Marshal's tools name buttons, and an error keeps its kind.
func TestToolAnswersNameButtons(t *testing.T) {
	out := string(toldReceipt(json.RawMessage(`{"occurrence_id":"mcp:1","state":"rejected","reason":"Merge it with /marshal merge order-1.","nextCommands":["/marshal status"]}`)))
	if !strings.Contains(out, "Merge it with [Merge order-1].") || !strings.Contains(out, "[Show the run]") || strings.Contains(out, "/marshal") || !strings.Contains(out, `"mcp:1"`) {
		t.Errorf("the receipt: %s", out)
	}
	cause := errors.New("order-1 is not merged")
	err := toldRefusal(proposalAuthRefusal(cause, "/marshal merge order-1"))
	if _, typed := marshal.RefusalOf(err); !typed || !errors.Is(err, cause) || !strings.Contains(err.Error(), "next: [Merge order-1]") {
		t.Errorf("the refusal: %v", err)
	}
}
