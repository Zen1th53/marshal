//go:build !governed

package app

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A committed symbolic link is not source: Git answers it with its target's
// name as a blob, so it is unread, never a file with no imports.
func TestArchitectureBlobsLeaveLinksUnread(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	cmd := exec.Command("git", "-C", dir, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader("../api/h.py")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "update-index", "--add", "--cacheinfo", "120000,"+strings.TrimSpace(string(out))+",internal/store/link.py")
	gitTest(t, dir, "commit", "-m", "link")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	blobs, err := readArchitectureBlobs(t.Context(), dir, head, []string{"internal/store/link.py", "internal/store/s.go"}, conformanceByteLimit)
	if err != nil || blobs.Unread["internal/store/link.py"] != "not a regular file" || blobs.Texts["internal/store/s.go"] == "" || len(blobs.Texts) != 1 {
		t.Fatalf("blobs = %v texts, %v unread, %v", len(blobs.Texts), blobs.Unread, err)
	}
	if report, err := r.ArchitectureCheck(t.Context(), head); err != nil || report.Status == archconform.Verified || report.UnknownCounts[archconform.KindUnread] != 1 {
		t.Fatalf("tree = %s %v %v", report.Status, report.UnknownCounts, err)
	}
}

// The gates read a Python import against the commit's own files: a name
// that the commit holds no Python module for is not a use of the part with
// that directory, and one it does hold is.
func TestGatesResolvePythonImportsByTheCommitsFiles(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/q.py", "import internal.api\n")
	gitTest(t, dir, "add", "internal/store/q.py")
	gitTest(t, dir, "commit", "-m", "python")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "py", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/q.py"}}
	if err := autoHandIn(t, s, task, h); err != nil {
		t.Fatalf("an import of a directory with no Python was returned: %v", err)
	}
	writeRepoFile(t, dir, "internal/api/__init__.py", "")
	gitTest(t, dir, "add", "internal/api/__init__.py")
	gitTest(t, dir, "commit", "-m", "api package")
	head = gitTest(t, dir, "rev-parse", "HEAD")
	h.ResultCommit = head
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("a use of a Python package passed: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "part store uses part api") {
		t.Fatalf("merge gate: %+v %v", gate.Blocking, err)
	}
	// A namespace package below the top level is a use too.
	gitTest(t, dir, "rm", "-q", "internal/api/__init__.py")
	writeRepoFile(t, dir, "internal/api/h.py", "")
	writeRepoFile(t, dir, "internal/store/q.py", "from internal import api\n")
	gitTest(t, dir, "add", "internal/api/h.py", "internal/store/q.py")
	gitTest(t, dir, "commit", "-m", "namespace package")
	h.ResultCommit = gitTest(t, dir, "rev-parse", "HEAD")
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("a use of a namespace package passed: %v", err)
	}
}

// Code in a directory named build is real Go code: its imports are read at
// hand-in and merge, so a forbidden use there is returned.
func TestGatesReadImportsUnderBuildDirectories(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/build/x.go", "package build\nimport \"example.com/shop/internal/api\"\nvar _ = api.Y\n")
	gitTest(t, dir, "add", "internal/store/build/x.go")
	gitTest(t, dir, "commit", "-m", "build package")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "b", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{"internal/store/build/x.go"}}
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("hand-in: %v", err)
	}
	gate, err := r.checkArchitectureChange(t.Context(), dir, base, head)
	if err != nil || !strings.Contains(strings.Join(gate.Blocking, "\n"), "part store uses part api") {
		t.Fatalf("merge gate: %+v %v", gate.Blocking, err)
	}
}

// A hand-in recorded with Git's quoted form of a non-ASCII name is still
// checked by the file's real path.
func TestHandInChecksNonASCIINamesByTheirRealPath(t *testing.T) {
	r, dir := conformanceRuntime(t, true)
	s := &MarshalService{runtime: r, Repository: dir}
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeRepoFile(t, dir, "internal/store/módulo.go", storeUsesAPI)
	gitTest(t, dir, "add", "internal/store/módulo.go")
	gitTest(t, dir, "commit", "-m", "non-ascii name")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	task := marshal.Task{PlanTaskID: "n", BaseCommit: base, Components: []string{"store"}}
	h := marshal.HandIn{BaseCommit: base, ResultCommit: head, FilesTouched: []string{`"internal/store/m\303\263dulo.go"`}}
	if err := autoHandIn(t, s, task, h); err == nil || !strings.Contains(err.Error(), "part store uses part api") {
		t.Fatalf("hand-in: %v", err)
	}
}

// A cite into a large file is resolved by counting its lines as the blob
// streams; a last line with no line break counts.
func TestArchitectureCitesCountLinesOfLargeFiles(t *testing.T) {
	_, dir := conformanceRuntime(t, true)
	writeRepoFile(t, dir, "assets/big.txt", "a\n"+strings.Repeat("x", 3<<20)+"\nlast")
	gitTest(t, dir, "add", "assets/big.txt")
	gitTest(t, dir, "commit", "-m", "big")
	head := gitTest(t, dir, "rev-parse", "HEAD")
	if resolved, err := verifyArchitectureCites(t.Context(), dir, head, [][]string{{"assets/big.txt:3"}}); err != nil || len(resolved) != 1 {
		t.Fatalf("resolved %v, %v", resolved, err)
	}
	if _, err := verifyArchitectureCites(t.Context(), dir, head, [][]string{{"assets/big.txt:4"}}); err == nil || !strings.Contains(err.Error(), "the file has 3 lines") {
		t.Fatalf("a line past the end resolved: %v", err)
	}
}
