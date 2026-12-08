package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestAE1SourceDiscoveryIsReadOnlyAndBounded(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "source.go"), []byte("fixture data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("source.go", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	got, err := discoverArchitectureSource(t.Context(), root)
	if err != nil || len(got.Entries) != 1 || got.Entries[0] != "source.go" || got.Trust != "unaccepted_source_discovery_data_only" {
		t.Fatalf("discovery: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".marshal")); !os.IsNotExist(err) {
		t.Fatalf("discovery wrote state: %v", err)
	}
	for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("Marshal metadata"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, ".marshal"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err = discoverArchitectureSource(t.Context(), root)
	if err != nil || len(got.Entries) != 1 || got.Entries[0] != "source.go" {
		t.Fatalf("discovery included Marshal state: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := discoverArchitectureSource(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := discoverArchitectureSource(t.Context(), "relative"); !errors.Is(err, model.ErrPolicyDenied) {
		t.Fatal(err)
	}
	for i := 0; i < 129; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("entry-%03d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	big, err := discoverArchitectureSource(t.Context(), root)
	if err != nil || !big.Truncated || big.Note == "" || len(big.Entries) != 128 {
		t.Fatalf("wide root must be truncated fairly, not refused: %d %v %q", len(big.Entries), err, big.Note)
	}
}

func TestArchitectureDiscoverySkipsDependenciesAndIgnoredAndStaysFair(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 700; i++ {
		write(fmt.Sprintf("node_modules/pkg%03d/index.js", i))
	}
	for i := 0; i < 700; i++ {
		write(fmt.Sprintf("aaa_big/file%03d.go", i))
	}
	write("secrets/prod.pem")
	write("zzz_src/main.go")
	write("src/app.go")
	write(".gitignore")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("secrets/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git unavailable: %v %s", err, out)
	}
	got, err := discoverArchitectureSource(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range got.Entries {
		if strings.HasPrefix(e, "node_modules") || strings.HasPrefix(e, "secrets") {
			t.Fatalf("dependency or ignored path listed: %s", e)
		}
	}
	for _, want := range []string{"src/app.go", "zzz_src/main.go"} {
		if !slices.Contains(got.Entries, want) {
			t.Fatalf("%s missing; one folder starved the budget: %d entries", want, len(got.Entries))
		}
	}
}

func TestArchitectureDiscoveryIncludesNestedModules(t *testing.T) {
	r := architectureServerRuntime(t)
	for _, name := range []string{"cli.py", "signer.py", "serializer.py", "encoding.py", ".marshal/private.py"} {
		path := filepath.Join(r.ProjectRoot(), "src", "library", name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := discoverArchitectureSource(t.Context(), r.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cli.py", "signer.py", "serializer.py", "encoding.py"} {
		if !slices.Contains(got.Entries, "src/library/"+name) {
			t.Errorf("%s absent from %v", name, got.Entries)
		}
	}
	if slices.Contains(got.Entries, "src/library/.marshal/private.py") {
		t.Fatal("included Marshal state")
	}
}
