package webboard

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestPlainAndFrameTextMaskPrivateValues(t *testing.T) {
	if got := plain("--token s3cr3t bob@example.com", 200); got != "--token [redacted] <email>" {
		t.Fatalf("plain = %q", got)
	}
	lim := vm.Board{Limits: []vm.ProviderLimits{{Provider: "codex", Label: "~/.codex", Email: "bo…@gmail.com"}}}
	limBody, err := encodeFrame(FromBoard(lim))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(limBody), "bo…@gmail.com") {
		t.Fatalf("limits email changed: %s", limBody)
	}
	b := vm.Board{
		Activity:  []vm.Event{{Kind: "note", Text: "mail bob@example.com"}},
		Tasks:     []vm.Task{{ID: "T1", Note: "ping bob@example.com"}},
		Approvals: []vm.Approval{{ID: "ap-1", Status: "requested", Command: "ssh deploy@host.example"}},
	}
	body, err := encodeFrame(FromBoard(b))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if strings.Contains(s, "bob@example.com") || strings.Count(s, "u003cemail") < 2 {
		t.Fatalf("e-mail reached the frame: %s", s)
	}
	if !strings.Contains(s, "ssh deploy@host.example") {
		t.Fatalf("approval command was masked: %s", s)
	}
}
