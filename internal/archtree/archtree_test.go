package archtree

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func modes(tree archconform.Tree) string {
	var out []string
	for _, e := range tree.Entries {
		out = append(out, e.Mode+" "+e.Path)
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// A commit and the working tree it was made from are listed with the same
// paths and modes, and read the same text: creating an architecture from
// disk and checking it from Git see one project.
func TestCommitAndWorkingTreeAgree(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "main.go", "package main\n")
	write(t, root, "lib/x.py", "import os\n")
	write(t, root, "run.sh", "#!/bin/sh\n")
	write(t, root, ".gitignore", "/ignored/\n")
	write(t, root, "ignored/skip.go", "package skip\n")
	if err := os.Chmod(filepath.Join(root, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../main.go", filepath.Join(root, "lib", "link.go")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	head := git(t, root, "rev-parse", "HEAD")
	ctx := context.Background()
	committed, err := Commit(ctx, root, head)
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	want := "100644 .gitignore\n100644 lib/x.py\n100644 main.go\n100755 run.sh\n120000 lib/link.go"
	if got := modes(committed); got != want {
		t.Fatalf("commit entries:\n%s", got)
	}
	if got := modes(working); got != want {
		t.Fatalf("working tree entries:\n%s", got)
	}
	for _, tree := range []archconform.Tree{committed, working} {
		texts, err := tree.Read([]string{"main.go", "lib/link.go", "absent.go"})
		if err != nil {
			t.Fatal(err)
		}
		if texts["main.go"] != "package main\n" || texts["lib/link.go"] != "../main.go" || len(texts) != 2 {
			t.Fatalf("texts = %q", texts)
		}
	}
	// An untracked file Git's ignores do not hide is part of the working
	// tree; a file deleted on disk is not.
	write(t, root, "new/n.go", "package n\n")
	if err := os.Remove(filepath.Join(root, "lib", "x.py")); err != nil {
		t.Fatal(err)
	}
	working, err = WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if got := modes(working); !strings.Contains(got, "new/n.go") || strings.Contains(got, "lib/x.py") || strings.Contains(got, "ignored/") {
		t.Fatalf("working tree entries:\n%s", got)
	}
}

// A file over the byte limit is unread with the reason, never read as empty.
func TestLargeFileIsUnreadWithAReason(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "big.go", "package big\n// "+strings.Repeat("x", ImportByteLimit)+"\n")
	write(t, root, "small.go", "package small\n")
	// A generated file of a few megabytes is read whole.
	write(t, root, "generated.go", "package generated\n// "+strings.Repeat("x", 3<<20)+"\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	ctx := context.Background()
	committed, err := Commit(ctx, root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]archconform.Tree{"commit": committed, "working tree": working} {
		texts := map[string]int{}
		unread := map[string]string{}
		err := tree.ReadImports([]string{"big.go", "small.go", "generated.go"}, func(file, text, why string) {
			if why == "" {
				texts[file] = len(text)
			} else {
				unread[file] = why
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, read := texts["big.go"]; read || texts["small.go"] != len("package small\n") || texts["generated.go"] < 3<<20 {
			t.Fatalf("%s: texts = %v", name, texts)
		}
		if len(unread) != 1 || unread["big.go"] != "larger than 16 MiB" {
			t.Fatalf("%s: unread = %v", name, unread)
		}
	}
}

func TestLargeImportSources(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	const big, tooBig, small = "src/big.ts", "src/too-big.ts", "src/z-small.ts"
	const target = "lib/value.ts"
	const statement = "\nexport { value } from '../lib/value.js'"
	write(t, root, big, "//"+strings.Repeat("x", ByteLimit+1-2-len(statement))+statement)
	write(t, root, tooBig, statement)
	if err := os.Truncate(filepath.Join(root, tooBig), ImportByteLimit+1); err != nil {
		t.Fatal(err)
	}
	write(t, root, small, statement)
	write(t, root, target, "export const value = 1;\n")
	if err := os.Symlink("big.ts", filepath.Join(root, "src/link.ts")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	committed, err := Commit(t.Context(), root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]archconform.Tree{"commit": committed, "working tree": working} {
		t.Run(name, func(t *testing.T) {
			texts, err := tree.Read([]string{big, small})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := texts[big]; ok || tree.Unread(big) != "larger than 512 KiB" || texts[small] != statement {
				t.Fatalf("ordinary read returned %d files with large file reason %q", len(texts), tree.Unread(big))
			}
			x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{big, "src/link.ts", small} {
				facts := x.Files[file]
				if facts == nil || !facts.Read || facts.Problem != nil || len(facts.Imports) != 1 || facts.Imports[0].Target != target || facts.Imports[0].Line != 2 {
					t.Fatalf("%s: %+v", file, facts)
				}
			}
			const reason = "larger than 16 MiB"
			facts := x.Files[tooBig]
			if facts == nil || facts.Read || facts.Problem == nil || facts.Problem.Kind != archconform.KindUnread || facts.Problem.Reason != reason || len(facts.Imports) != 0 {
				t.Fatalf("%s: %+v", tooBig, facts)
			}
			contract := projectcontext.Contract{ExplicitDependencies: true,
				Components: []projectcontext.Component{{ID: "src", Paths: []string{"src"}}, {ID: "lib", Paths: []string{"lib"}}},
				Compiled:   &projectcontext.Compiled{Engine: archconform.EngineVersion},
			}
			report, err := archconform.CheckExtraction(contract, x)
			if err != nil {
				t.Fatal(err)
			}
			if report.UnknownCounts[archconform.KindUnread] != 1 || len(report.Edges) != 3 {
				t.Fatalf("whole-tree edges = %v, unknowns = %v", report.Edges, report.Unknown)
			}
			findings, unknowns, err := archconform.CheckChanged(archconform.NewMap(contract), x.Snapshot(), []string{big, tooBig}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(findings) != 1 || findings[0].File != big || findings[0].Kind != archconform.KindUndeclaredDependency ||
				len(unknowns) != 1 || unknowns[0].File != tooBig || unknowns[0].Kind != archconform.KindUnread || unknowns[0].Reason != reason {
				t.Fatalf("changed-file findings = %v, unknowns = %v", findings, unknowns)
			}
			contract.Compiled = nil
			report, err = archconform.CheckTree(contract, tree)
			if err != nil {
				t.Fatal(err)
			}
			if report.UnknownCounts[archconform.KindUnread] != 2 || len(report.Edges) != 2 ||
				report.Unknown[0].File != "src/link.ts" || report.Unknown[0].Reason != "not a regular file" ||
				report.Unknown[1].File != tooBig || report.Unknown[1].Reason != reason {
				t.Fatalf("legacy whole-tree edges = %v, unknowns = %v", report.Edges, report.Unknown)
			}
		})
	}
}

func TestLargePythonImportEvidence(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	padding := "#" + strings.Repeat("x", ByteLimit) + "\n"
	write(t, root, "config.toml", padding+"[tool.setuptools.package-dir]\n\"\" = \"custom\"\n")
	if err := os.Symlink("config.toml", filepath.Join(root, "pyproject.toml")); err != nil {
		t.Fatal(err)
	}
	const initializer = "custom/pkg/__init__.py"
	write(t, root, initializer, padding+"value = 1\n")
	write(t, root, "custom/pkg/value.py", "value = 2\n")
	write(t, root, "custom/pkg/client.py", "from . import value\n")
	write(t, root, "app.py", padding+"import pkg\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	committed, err := Commit(t.Context(), root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	working, err := WorkingTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]archconform.Tree{"commit": committed, "working tree": working} {
		t.Run(name, func(t *testing.T) {
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"app.py", "custom/pkg/client.py"} {
				facts := x.Files[file]
				if facts == nil || facts.Problem != nil || len(facts.Imports) != 1 || facts.Imports[0].Target != initializer {
					t.Fatalf("%s facts = %+v, want import resolved to %s", file, facts, initializer)
				}
			}
		})
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestImportBlobsAreVisitedBeforeReadingTheNextBlob(t *testing.T) {
	files := []string{"a.ts", "b.ts", "c.ts"}
	const size = ByteLimit + 1
	object := fmt.Sprintf("oid blob %d\n%s\n", size, strings.Repeat("x", size))
	visited := 0
	var readers []io.Reader
	for i, file := range files {
		body := strings.NewReader(object)
		readers = append(readers, readerFunc(func(p []byte) (int, error) {
			if body.Len() > 0 && visited != i {
				t.Fatalf("reading %s after visiting %d files, want %d", file, visited, i)
			}
			return body.Read(p)
		}))
	}
	stream := bufio.NewReaderSize(io.MultiReader(readers...), 64<<10)
	err := scanBlobs(stream, files, ImportByteLimit, func(path, text, unread string) {
		if path != files[visited] || len(text) != size || unread != "" {
			t.Fatalf("visit %d: path %q, size %d, unread %q", visited, path, len(text), unread)
		}
		visited++
	})
	if err != nil || visited != len(files) {
		t.Fatalf("visited %d files: %v", visited, err)
	}
}

// A directory that is not a Git repository is walked, without Git's own
// folder, installed packages or Marshal's state.
func TestWorkingTreeWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", "package main\n")
	write(t, root, "node_modules/m/i.js", "x")
	write(t, root, ".marshal/state.go", "x")
	write(t, root, "pkg/testdata/t.go", "package t\n")
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	tree, err := WorkingTree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := modes(tree); got != "100644 main.go\n100644 pkg/testdata/t.go" {
		t.Fatalf("entries:\n%s", got)
	}
}

func digest(t *testing.T, tree archconform.Tree) string {
	t.Helper()
	snap, err := archconform.NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Digest()
}

// The working tree's digest is the digest of its commit while nothing has
// changed, and changes with any content: an edit that keeps a file's size,
// an untracked file, a retargeted link, a deleted file. Marshal's own state
// folder never counts.
func TestWorkingTreeDigestFollowsContent(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "main.go", "package main\n\nvar a = 1\n")
	write(t, root, "lib/x.py", "import os\n")
	if err := os.Symlink("x.py", filepath.Join(root, "lib", "link.py")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")
	ctx := context.Background()
	committed, err := Commit(ctx, root, git(t, root, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		tree, err := WorkingTree(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range tree.Entries {
			if e.Blob == "" {
				t.Fatalf("%s has no object ID", e.Path)
			}
		}
		return digest(t, tree)
	}
	clean := read()
	if want := digest(t, committed); clean != want {
		t.Fatalf("a clean working tree reads %s, its commit %s", clean, want)
	}
	seen := map[string]string{clean: "clean"}
	step := func(name string, change func()) {
		t.Helper()
		change()
		got := read()
		if earlier, dup := seen[got]; dup {
			t.Fatalf("%s: the digest is the one of %q", name, earlier)
		}
		seen[got] = name
	}
	write(t, root, ".marshal/state.json", "{}")
	if read() != clean {
		t.Fatal("Marshal's state folder changed the digest")
	}
	step("same-size edit", func() { write(t, root, "main.go", "package main\n\nvar a = 2\n") })
	step("untracked file", func() { write(t, root, "new.ts", "export {}\n") })
	step("untracked file edited", func() { write(t, root, "new.ts", "export  {}\n") })
	step("link retargeted", func() {
		if err := os.Remove(filepath.Join(root, "lib", "link.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../main.go", filepath.Join(root, "lib", "link.py")); err != nil {
			t.Fatal(err)
		}
	})
	step("file deleted", func() {
		if err := os.Remove(filepath.Join(root, "lib", "x.py")); err != nil {
			t.Fatal(err)
		}
	})
	// Putting everything back gives the first digest again.
	git(t, root, "checkout", "-q", "--", ".")
	if err := os.Remove(filepath.Join(root, "new.ts")); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != clean {
		t.Fatalf("restored tree reads %s, want %s", got, clean)
	}
}

// A directory that is not a Git repository still gets a content digest.
func TestWorkingTreeDigestWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.py", "import b\n")
	write(t, root, "b.py", "x = 1\n")
	ctx := context.Background()
	first, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "b.py", "x = 2\n")
	second, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if digest(t, first) == digest(t, second) {
		t.Fatal("an edit did not change the digest")
	}
	// The same bytes hash as Git hashes a blob.
	want := git(t, root, "hash-object", "--no-filters", "a.py")
	for _, e := range first.Entries {
		if e.Path == "a.py" && e.Blob != want {
			t.Fatalf("blob id = %q, git says %q", e.Blob, want)
		}
	}
}

func TestWorkingTreeCountsIndexedFileUnderSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "pkg/a.go", "package original\n")
	git(t, root, "add", "pkg/a.go")
	git(t, root, "commit", "-qm", "track source")
	write(t, outside, "a.go", "package outside\n")
	if err := os.RemoveAll(filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	tree, err := WorkingTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	const file = "pkg/a.go"
	texts, err := tree.Read([]string{file})
	if err != nil {
		t.Fatal(err)
	}
	if got := texts[file]; got != "" || !strings.Contains(tree.Unread(file), "symbolic link") {
		t.Errorf("read %q, unread reason %q", got, tree.Unread(file))
	}
	c := exactFixture("pkg")
	r, err := archconform.CheckTree(c, tree)
	if err != nil || r.Status != archconform.Partial || r.UnknownCounts[archconform.KindUnread] != 1 {
		t.Fatalf("indexed source should be counted unread: %s %+v %v", r.Status, r.Unknown, err)
	}
}

func TestCommitPreservesSpacePrefixedSource(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "go.mod", "module example.org/app\n")
	write(t, root, "main.go", "package main\n")
	write(t, root, " main.go", "package main\nimport _ \"example.org/app/lib\"\n")
	write(t, root, "lib/a.go", "package lib\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "track distinct names")
	tree, err := Commit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	c := exactFixture("*")
	c.Components = append(c.Components, projectcontext.Component{ID: "lib", Paths: []string{"lib"}})
	r, err := archconform.CheckTree(c, tree)
	if err != nil || r.Status != archconform.Drifted || r.Checked != 3 || len(r.Edges) != 1 || r.Edges[0].File != " main.go" || r.Edges[0].Uses != "lib" {
		t.Fatalf("distinct tracked source was lost: %s checked=%d edges=%+v, %v", r.Status, r.Checked, r.Edges, err)
	}
}

func TestSourceExtractionOnlyFollowsConfinedLinks(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, " body.inc", "import other\n")
	write(t, root, "other.py", "")
	for link, target := range map[string]string{
		"good.py":    " body.inc",
		"missing.py": "missing/../ body.inc",
		"parent.py":  "dirlink/../ body.inc",
		"dirlink":    ".",
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "track source links")
	for name, load := range map[string]func() (archconform.Tree, error){
		"commit":      func() (archconform.Tree, error) { return Commit(t.Context(), root, "HEAD") },
		"workingTree": func() (archconform.Tree, error) { return WorkingTree(t.Context(), root) },
	} {
		t.Run(name, func(t *testing.T) {
			tree, err := load()
			if err != nil {
				t.Fatal(err)
			}
			x, err := archconform.Extract(tree, archconform.ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := x.Files["good.py"]; got == nil || !got.Read || len(got.Imports) != 1 || got.Imports[0].Target != "other.py" {
				t.Errorf("good.py should resolve the import in its target: %+v", got)
			}
			for _, file := range []string{"missing.py", "parent.py"} {
				if got := x.Files[file]; got == nil || got.Read || got.Problem == nil || got.Problem.Kind != archconform.KindUnread {
					t.Errorf("%s should be counted unread: %+v", file, got)
				}
			}
		})
	}
}

func TestWorkingTreeReportsUnreadableDirectory(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module example.org/app\n")
	write(t, root, "main.go", "package main\n")
	write(t, root, "locked/hidden.go", "package hidden\n")
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.ReadDir(locked); !os.IsPermission(err) {
		t.Skipf("directory remains readable: %v", err)
	}
	tree, err := WorkingTree(t.Context(), root)
	if err != nil {
		if !strings.Contains(err.Error(), "locked") {
			t.Fatalf("directory not identified: %v", err)
		}
		return
	}
	r, err := archconform.CheckTree(exactFixture("*"), tree)
	if err != nil || r.Status == archconform.Verified || len(r.Unknown) == 0 {
		t.Fatalf("unreadable subtree omitted: %s %+v %v", r.Status, r.Unknown, err)
	}
}

func TestCommitCannotAnchorDanglingSymlink(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	if err := os.Symlink("missing.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "link.txt")
	git(t, root, "commit", "-qm", "track dangling link")
	tree, err := Commit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	c := exactFixture("*")
	c.SourceAnchors = []string{"link.txt:1"}
	r, err := archconform.CheckTree(c, tree)
	if err != nil || r.Status == archconform.Verified || len(r.Findings)+len(r.Unknown) == 0 {
		t.Fatalf("dangling link verified: %s findings=%+v unknown=%+v, %v", r.Status, r.Findings, r.Unknown, err)
	}
}

func TestCommitLineAnchorUsesLinkTargetContents(t *testing.T) {
	for _, tc := range []struct {
		target string
		want   archconform.Status
	}{
		{" target.txt", archconform.Verified},
		{"missing/../ target.txt", archconform.Partial},
	} {
		t.Run(tc.target, func(t *testing.T) {
			root := t.TempDir()
			git(t, root, "init", "-q")
			write(t, root, " target.txt", "first line\nsecond line\n")
			if err := os.Symlink(tc.target, filepath.Join(root, "link.txt")); err != nil {
				t.Fatal(err)
			}
			git(t, root, "add", "-A")
			git(t, root, "commit", "-qm", "track anchor and target")
			tree, err := Commit(t.Context(), root, "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			c := exactFixture("*")
			c.SourceAnchors = []string{"link.txt:2"}
			r, err := archconform.CheckTree(c, tree)
			if err != nil || r.Status != tc.want {
				t.Fatalf("anchor status = %s, wanted %s, findings=%v unknown=%v, %v", r.Status, tc.want, r.Findings, r.Unknown, err)
			}
		})
	}
}

func TestWorkingTreeBoundsSparseFileHash(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "big.go", "package big\n")
	file := filepath.Join(root, "big.go")
	if err := os.Truncate(file, 1<<40); err != nil {
		t.Fatal(err)
	}
	// Release a reader that ignores cancellation without processing a TiB.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	truncated := make(chan struct{})
	timer := time.AfterFunc(4*time.Second, func() {
		_ = os.Truncate(file, 0)
		close(truncated)
	})
	defer func() {
		if !timer.Stop() {
			<-truncated
		}
	}()
	tree, err := WorkingTree(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := archconform.CheckTree(exactFixture("*"), tree)
	if err != nil || r.Status != archconform.Partial || len(r.Unknown) != 1 || r.Unknown[0].Reason != LargerThan(ImportByteLimit) {
		t.Fatalf("oversized source: %s %+v %v", r.Status, r.Unknown, err)
	}
}

func exactFixture(own string) projectcontext.Contract {
	return projectcontext.Contract{
		ID: "fixture", Revision: 1, ExplicitDependencies: true,
		Compiled:   &projectcontext.Compiled{Engine: archconform.EngineVersion},
		Components: []projectcontext.Component{{ID: "app", Paths: []string{own}}},
	}
}

func TestWorkingTreeCountsAbsentSkipWorktreeSource(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, "a.go", "package a\n")
	git(t, root, "add", "a.go")
	git(t, root, "update-index", "--skip-worktree", "a.go")
	if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	tree, err := WorkingTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := archconform.CheckTree(exactFixture("*"), tree)
	if err != nil || r.Status != archconform.Partial || r.UnknownCounts[archconform.KindUnread] != 1 ||
		!strings.Contains(r.Unknown[0].Reason, "working-tree file is absent") {
		t.Fatalf("missing sparse source: %s %+v %v", r.Status, r.Unknown, err)
	}
}

func TestWorkingTreeRefusesToParseBytesOutsideItsDigest(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", "package a\n")
	tree, err := WorkingTree(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "a.go", "package b\n")
	visits := 0
	err = tree.ReadImports([]string{"a.go"}, func(_, _, _ string) { visits++ })
	if err == nil || visits != 0 {
		t.Fatalf("source changed after hashing: %d visits, err=%v", visits, err)
	}
}

func TestWorkingTreeOpenRejectsParentReplacedAfterStat(t *testing.T) {
	root := t.TempDir()
	const rel = "pkg/a.go"
	write(t, root, rel, "package a\n")
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	info, err := LstatWorkingPath(dir, rel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "pkg"), filepath.Join(root, "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	f, err := openWorkingFile(rootFS{dir}, rel, info)
	if err == nil {
		f.Close()
		t.Fatal("opened the original inode through a replaced parent")
	}
}

func TestWorkingTreeCopyStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	src := readerFunc(func(p []byte) (int, error) {
		// There is more data available, but cancellation during the first
		// read must prevent starting the next one.
		calls++
		cancel()
		return len(p), nil
	})
	buf := make([]byte, 32<<10)
	n, err := copyWorkingFile(ctx, io.Discard, src, ImportByteLimit, buf)
	if calls != 1 || n == 0 || err != context.Canceled {
		t.Fatalf("copied %d bytes in %d reads, err=%v", n, calls, err)
	}
}

func TestTreeAnchorsUseGoSymlinkTargetContents(t *testing.T) {
	for _, tc := range []struct {
		target, text, cite string
		want               archconform.Status
	}{
		{"empty.go", "", ":1", archconform.Drifted},
		{"real.go", "package pkg\n" + strings.Repeat("\n", 18) + "func Run() {}\n", ":20", archconform.Verified},
		{"real.go", "package pkg\n" + strings.Repeat("\n", 18) + "func Run() {}\n", "#Run", archconform.Verified},
	} {
		t.Run(tc.target+tc.cite, func(t *testing.T) {
			root := t.TempDir()
			git(t, root, "init", "-q")
			write(t, root, "go.mod", "module example.com/app\n")
			write(t, root, "pkg/"+tc.target, tc.text)
			if err := os.Symlink(tc.target, filepath.Join(root, "pkg", "link.go")); err != nil {
				t.Fatal(err)
			}
			git(t, root, "add", "-A")
			git(t, root, "commit", "-qm", "track anchor and target")
			commit, err := Commit(t.Context(), root, "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			working, err := WorkingTree(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			c := exactFixture("pkg")
			c.SourceAnchors = []string{"pkg/link.go" + tc.cite}
			for name, tree := range map[string]archconform.Tree{"commit": commit, "working": working} {
				report, err := archconform.CheckTree(c, tree)
				if err != nil || report.Status != tc.want {
					t.Errorf("%s anchor = %s, want %s, findings=%v unknown=%v, %v", name, report.Status, tc.want, report.Findings, report.Unknown, err)
				}
			}
		})
	}
}
