package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	if _, err := discoverArchitectureSource(t.Context(), root); !errors.Is(err, model.ErrPolicyDenied) {
		t.Fatal("unbounded directory discovery permitted", err)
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
