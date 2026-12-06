//go:build !governed

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func TestProjectContractAnchorReadUsesTheRightReader(t *testing.T) {
	t.Run("outside parent", func(t *testing.T) {
		root, outside := t.TempDir(), t.TempDir()
		writeRepoFile(t, outside, "passwd", "fixture\n")
		if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
			t.Fatal(err)
		}
		c := projectcontext.Contract{SourceAnchors: []string{"sub/passwd:1"}}
		if err := validateProjectCoverage(t.Context(), root, c, nil, "cover the project"); err == nil {
			t.Fatal("an anchor outside the repository was accepted")
		}
	})
	t.Run("large compiled and legacy file", func(t *testing.T) {
		root := t.TempDir()
		writeRepoFile(t, root, "go.mod", "module example.com/app\n")
		writeRepoFile(t, root, "big.go", "package big\n"+strings.Repeat("// "+strings.Repeat("x", 58)+"\n", 9999))
		c := projectcontext.Contract{
			Components:    []projectcontext.Component{{ID: "app", Paths: []string{"big.go"}}},
			SourceAnchors: []string{"big.go:10"},
		}
		err := validateProjectCoverage(t.Context(), root, c, nil, "cover the project")
		if err == nil || strings.Contains(err.Error(), "no such file") || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("legacy large anchor error = %v", err)
		}
		c.Compiled = &projectcontext.Compiled{Engine: archconform.EngineVersion}
		// With an existing compilation, submission must use that evidence
		// without opening the working tree again.
		if err := validateProjectCoverage(t.Context(), filepath.Join(root, "absent"), c, &archconform.Compilation{}, "cover the project"); err != nil {
			t.Errorf("already compiled contract was refused: %v", err)
		}
	})
}
