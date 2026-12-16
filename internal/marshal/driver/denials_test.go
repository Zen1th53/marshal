package driver

import (
	"os"
	"slices"
	"testing"
)

func TestAgyDeniedTools(t *testing.T) {
	var hints denialList
	hints.agyHints(`no output produced — a tool required the "write_file" permission`)
	if !slices.Equal(hints, []string{"write_file"}) {
		t.Fatal(hints)
	}
	// Reconstructed from the scrubbed read report and the existing command event.
	stream, err := os.ReadFile("testdata/agy-denials.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	stream = append(stream, []byte(`{"event":"result","result":{"denied_actions":["read_file","RunCommand","list_dir","mcp__docs__find"]}}`)...)
	want := []string{"read_file: ~/work/acme-specs/rules.txt", "Bash: php bin/check", "list_dir", "MCP docs/find"}
	for _, manual := range []bool{true, false} {
		if got := agyPermissionDenials(stream, manual); !slices.Equal(got, want) {
			t.Fatalf("got %q", got)
		}
	}
}

func TestClaudeDeniedTools(t *testing.T) {
	stream := []byte(`{"type":"result","permission_denials":[{"tool_name":"Read","tool_input":{"file_path":"~/work/acme specs/rules.txt"}},{"tool_name":"Edit","tool_input":{"file_path":"a","old_string":"omitted"}},{"tool_name":"Write","tool_input":{"file_path":"b","content":"omitted"}},{"tool_name":"WebFetch","tool_input":{"url":"https://example.org/spec?private=omitted#details"}},{"tool_name":"Bash","tool_input":{"command":"php -v"}},{"tool_name":"mcp__docs__find"}]}`)
	want := []string{"Read: ~/work/acme specs/rules.txt", "Edit: a", "Write: b", "WebFetch: https://example.org/spec", "Bash: php -v", "MCP docs/find"}
	if got := claudePermissionDenials(stream, true, ""); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestAgyOtherDeniedTools(t *testing.T) {
	stream := []byte(`{"step_update":{"state":"ERROR","tool_name":"write_file","tool_info":{"parameters":{"TargetFile":"~/work/acme specs/a","Content":"omitted"},"error":{"message":"auto-denied"}}}}
{"step_update":{"state":"ERROR","tool_name":"list_dir","tool_info":{"error":{"message":"permission check failed for list_dir \"~/work/acme specs\""}}}}
{"step_update":{"state":"ERROR","tool_name":"other","tool_info":{"parameters":{"Path":"a"},"error":{"message":"permission denied"}}}}
{"step_update":{"state":"ERROR","tool_name":"read_file","tool_info":{"error":{"message":"file missing"}}}}
{"result":{"denied_actions":[{"tool_name":"write_file"},"mcp__docs__lookup"]}}`)
	want := []string{"write_file: ~/work/acme specs/a", "list_dir: ~/work/acme specs", "other: a", "MCP docs/lookup"}
	if got := agyPermissionDenials(stream, true); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}
