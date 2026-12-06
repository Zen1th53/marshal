package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type Repository struct {
	path string
}

func New(t testing.TB) *Repository {
	t.Helper()

	// Production opens a project at its resolved root (project.Discover), so
	// the fixture does too: on macOS the default TMPDIR is under /var, a
	// symlink to /private/var.
	//
	// Go's t.TempDir creates a group-writable "001" subdirectory under an
	// otherwise private base directory. Tests that enforce strict filesystem
	// ownership (for example Marshal event-artifact storage) need an owner-only
	// directory, so create one directly under the system temporary directory.
	base, err := os.MkdirTemp("", "testgit-")
	if err != nil {
		t.Fatalf("create testgit directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatalf("secure testgit directory: %v", err)
	}
	path := Canonical(t, base)
	run(t, path, "git", "init", "-b", "main")
	// Keep automatic maintenance from changing fixture metadata after Git
	// exits, and give the fixture an identity. Appending the settings to the
	// repository's own config writes what five `git config` calls would; it
	// saves five processes in a helper most packages call per test.
	appendLocalConfig(t, path, "[gc]\n\tauto = 0\n\tautoDetach = false\n"+
		"[maintenance]\n\tauto = false\n"+
		"[user]\n\tname = MARSHAL Test\n\temail = marshal-test@example.invalid\n")
	run(t, path, "git", "commit", "--allow-empty", "-m", "initial")
	return &Repository{path: path}
}

func appendLocalConfig(t testing.TB, repo, text string) {
	t.Helper()
	config := filepath.Join(repo, ".git", "config")
	file, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", config, err)
	}
	if _, err := file.WriteString(text); err != nil {
		file.Close()
		t.Fatalf("write %s: %v", config, err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close %s: %v", config, err)
	}
}

func (r *Repository) Path() string {
	return r.path
}

func (r *Repository) HEAD(t testing.TB) string {
	t.Helper()
	return run(t, r.path, "git", "rev-parse", "HEAD")
}

func run(t testing.TB, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v: %s", name, strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func Canonical(t testing.TB, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return resolved
}

// SignedCommit creates a descendant with a signature header. Its dummy signature
// is sufficient to exercise Git's verifier dispatch without signing credentials.
func SignedCommit(t testing.TB, dir, format string) string {
	t.Helper()
	label := map[string]string{"openpgp": "PGP SIGNATURE", "x509": "SIGNED MESSAGE", "ssh": "SSH SIGNATURE"}[format]
	if label == "" {
		t.Fatalf("unknown signature format %q", format)
	}
	tree := run(t, dir, "git", "rev-parse", "HEAD^{tree}")
	parent := run(t, dir, "git", "rev-parse", "HEAD")
	content := "tree " + tree + "\nparent " + parent + "\nauthor Test <test@example.invalid> 1700000000 +0000\ncommitter Test <test@example.invalid> 1700000000 +0000\ngpgsig -----BEGIN " + label + "-----\n dummy\n -----END " + label + "-----\n\nsigned descendant\n"
	cmd := exec.Command("git", "-C", dir, "hash-object", "-t", "commit", "-w", "--stdin")
	cmd.Stdin = strings.NewReader(content)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("write signature-bearing commit: %v: %s", err, output)
	}
	commit := strings.TrimSpace(string(output))
	if got := run(t, dir, "git", "cat-file", "commit", commit); !strings.Contains(got, "gpgsig -----BEGIN "+label) {
		t.Fatal("missing signature header")
	}
	return commit
}
