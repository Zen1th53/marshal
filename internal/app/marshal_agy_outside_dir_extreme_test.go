//go:build !governed

package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Every final check on agy failed with "read_file permission denied": the
// verifier's proof files sit in a temporary folder outside the project, and
// agy's headless mode refuses reads outside its workspace unless the folder
// is added. The folders a role turn's prompt names now reach agy as
// --add-dir, as they reach Claude.
func TestMarshalAGYTurnAddsTheOutsideFoldersItsPromptNames(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires host python3")
	}
	root := t.TempDir()
	captured := filepath.Join(root, "argv.json")
	pathJSON, _ := json.Marshal(captured)
	output, _ := json.Marshal(map[string]any{
		"conversation_id": "owned-host-agy",
		"response":        `{"Verdict":"return","Reviewer":"host","Reasons":["Explicit host observation"],"EvidenceRefs":["diff"]}`,
	})
	outputJSON, _ := json.Marshal(string(output))
	script := "#!" + python + "\nimport json, sys\nwith open(" + string(pathJSON) + ", 'w') as f:json.dump(sys.argv[1:], f)\nprint(" + string(outputJSON) + ")\n"
	bin := filepath.Join(root, "agy")
	if err = os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(outside, "proof.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := &MarshalCLI{Provider: "agy", Binary: bin, Dir: root}
	ctx := requiredMarshalTestContext(t, cli)
	var review marshal.Review
	if err = cli.turn(ctx, "Read "+outside+"/proof.json and judge the exact hand-in", marshalReviewSchema, &review); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(captured)
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err = json.Unmarshal(data, &argv); err != nil {
		t.Fatal(err)
	}
	at := slices.Index(argv, "--add-dir")
	if at < 0 || at+1 >= len(argv) || argv[at+1] != outside {
		t.Fatalf("agy argv has no --add-dir %s: %q", outside, argv)
	}
}

func TestAGYAddDirArgsUsesPairs(t *testing.T) {
	if got := agyAddDirArgs([]string{"--add-dir=/a", "--other", "--add-dir="}); !slices.Equal(got, []string{"--add-dir", "/a"}) {
		t.Fatalf("agyAddDirArgs = %q", got)
	}
}
