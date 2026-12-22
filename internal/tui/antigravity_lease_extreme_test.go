//go:build linux && !governed

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// The agy Marshal gets a proposal lease for MARSHAL's server, which the host
// names over agy's protocol. Nothing is written into the project.
func TestAntigravityMarshalGetsAProposalLease(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-agy-lease", false)
	root := w.runtime.ProjectRoot()
	args, env, dir, err := prepareMarshalLaunch("antigravity", root, nil, "MARSHAL PROTOCOL\nTest launch", false, "")
	if err != nil {
		t.Fatal(err)
	}
	args, env, dir, err = w.prepareProposalMCP(t.Context(), "antigravity", root, args, env, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dir.remove)
	if _, err := os.Stat(filepath.Join(root, ".agents")); dir.workspaceMCP != "" || !os.IsNotExist(err) {
		t.Fatalf("the launch wrote into the project (%v)", err)
	}
	var path string
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "MARSHAL_PROPOSAL_MCP_CONFIG="); ok {
			path = v
		}
	}
	if path == "" {
		t.Fatalf("no proposal lease in the agy environment: %q", env)
	}
	if _, err := proposalmcp.LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), "INTAKE ONLY") {
		t.Fatal("a leased agy Marshal was told it is intake only")
	}
}

// `marshal agy` starts the person's own agy session before the Marshal
// chat; that session writes the workspace file first. The Marshal chat must
// still recognise the file as MARSHAL's and get its lease (it used to treat
// it as the person's file and stay intake-only).
func TestAntigravityMarshalLeaseAfterAPlainSessionWroteTheFile(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-agy-lease-second", false)
	root := w.runtime.ProjectRoot()
	_, _, plain, err := configureMarshalMCP("antigravity", root, []string{"--print", "x"}, nil, nil, "session", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	defer plain.remove()
	if plain.workspaceMCP == "" {
		t.Fatal("the first session did not create the workspace file")
	}
	args, env, dir, err := prepareMarshalLaunch("antigravity", root, nil, "MARSHAL PROTOCOL\nTest launch", false, "")
	if err != nil {
		t.Fatal(err)
	}
	_, env, dir, err = w.prepareProposalMCP(t.Context(), "antigravity", root, args, env, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dir.remove)
	if dir.workspaceMCP != "" {
		t.Fatal("the Marshal chat took over a file another session created")
	}
	leased := false
	for _, e := range env {
		leased = leased || strings.HasPrefix(e, "MARSHAL_PROPOSAL_MCP_CONFIG=")
	}
	if !leased {
		t.Fatal("the Marshal chat got no proposal lease")
	}
}
