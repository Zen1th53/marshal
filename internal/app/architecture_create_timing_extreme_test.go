//go:build !governed

package app

import (
	"fmt"
	"testing"
	"time"
)

// P70: a Manual "draft the architecture from the code" on a project with no
// architecture is MARSHAL's own structure draft, with no model. It is stored
// as revision 1 in seconds on a three-file repo and on a repo of a few
// hundred files, so the Board's Accept names a revision that exists.
func TestStructureDraftIsStoredInSecondsOnSmallAndMidRepos(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, root string) int
	}{
		{"three files", func(t *testing.T, root string) int {
			writeRepoFile(t, root, "wc.py", "import sys\n\n\ndef count(text):\n    return len(text.split())\n\n\nif __name__ == \"__main__\":\n    print(count(sys.stdin.read()))\n")
			writeRepoFile(t, root, "test_wc.py", "from wc import count\n\n\ndef test_count():\n    assert count(\"a b\") == 2\n")
			writeRepoFile(t, root, "README.md", "# wc\n\nCounts words.\n")
			return 3
		}},
		{"few hundred files", func(t *testing.T, root string) int {
			n := 0
			for p := range 20 {
				pkg := fmt.Sprintf("pkg%02d", p)
				writeRepoFile(t, root, pkg+"/__init__.py", "")
				n++
				for f := range 15 {
					body := fmt.Sprintf("def f%d():\n    return %d\n", f, f)
					if p > 0 && f == 0 {
						body = fmt.Sprintf("from pkg%02d import m00\n\n", p-1) + body
					}
					writeRepoFile(t, root, fmt.Sprintf("%s/m%02d.py", pkg, f), body)
					n++
				}
			}
			writeRepoFile(t, root, "README.md", "# mid\n")
			return n + 1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := browserContextRuntime(t)
			root := rt.ProjectRoot()
			files := tc.write(t, root)
			gitTest(t, root, "add", "-A")
			gitTest(t, root, "commit", "-m", "fixture")
			started := time.Now()
			draft, err := rt.RegisterProjectStructureDraft(t.Context())
			elapsed := time.Since(started)
			if err != nil || !draft.Registered || draft.Contract.Revision != 1 || draft.Parts == 0 {
				t.Fatalf("draft = %+v, %v", draft, err)
			}
			pending, found, err := rt.Store().ReadPendingProjectContract(t.Context(), rt.ProjectContractBinding(), StructureLaunch)
			if err != nil || !found || pending.Revision != 1 || pending.Digest != draft.Digest {
				t.Fatalf("pending = %+v %v %v", pending, found, err)
			}
			t.Logf("P70 timing: %d files -> %d parts, revision %d stored in %s (no model)", files, draft.Parts, pending.Revision, elapsed)
			if elapsed > 15*time.Second {
				t.Fatalf("the no-model draft took %s", elapsed)
			}
		})
	}
}
