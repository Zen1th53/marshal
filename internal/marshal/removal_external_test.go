//go:build external && unix

package marshal

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The real program, built, installed and removed by its own button. All that it can reach is in
// one folder of this test: its home, its state, its temporary files and its PATH, on which there
// is nothing but Git.
func TestMarshalRemovesItself(t *testing.T) {
	all, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{all}, parts...)...) }
	home, bin, state, project := at("home"), at("home", ".local", "bin"), at("state"), at("project")
	for _, folder := range []string{bin, state, project, at("tmp"), at("path")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path, text string) string {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("this computer has no Git")
	}
	if err := os.Symlink(git, at("path", "git")); err != nil {
		t.Fatal(err)
	}
	built := at("built")
	if out, err := exec.Command("go", "build", "-o", built, "github.com/Zen1th53/marshal/cmd/marshal").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	copied := func(path string) string {
		data, err := os.ReadFile(built)
		if err == nil {
			err = os.WriteFile(path, data, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	env := []string{
		"HOME=" + home, "ZDOTDIR=" + home, "TMPDIR=" + at("tmp"), "PATH=" + at("path"), stateVariable + "=" + state,
		"MARSHAL_CLOUD_ENDPOINT=off", "MARSHAL_WEB_OPEN=0", "MARSHAL_NO_UPDATE_CHECK=1", "GIT_CONFIG_NOSYSTEM=1", "LANG=C.UTF-8",
	}
	link := regexp.MustCompile(`Marshal is open at (\S+)`)
	begin := func(program string) (*page, *exec.Cmd, chan error, *lockedText) {
		cmd, said := exec.Command(program), &lockedText{first: make(chan struct{})}
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = project, env, said, said
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // no terminal, so it only serves its page
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		over := make(chan error, 1)
		go func() { over <- cmd.Wait(); close(over) }()
		t.Cleanup(func() {
			_ = cmd.Process.Kill() // nothing when it has ended
			<-over
		})
		soonTrue(t, "its link", func() bool { return link.MatchString(said.String()) })
		return visitLink(t, link.FindStringSubmatch(said.String())[1]), cmd, over, said
	}
	ends := func(over chan error, said *lockedText) {
		t.Helper()
		select {
		case err := <-over:
			if err != nil {
				t.Fatalf("%v %s", err, said)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("it did not end: %s", said)
		}
	}
	there := func(path string) bool { _, err := os.Lstat(path); return !errors.Is(err, fs.ErrNotExist) }
	uninstall := map[string]any{"section": "install", "action": "uninstall", "confirmed": true}

	// The user's own things, and between them what the installer and the updates left.
	const before, after = "export EDITOR=vi\n", "alias ll='ls -l'\n"
	block := "\n# Added by the Marshal installer\nexport PATH=\"" + bin + ":$PATH\"\n"
	zsh, profile := put(at("home", ".zshrc"), before+block+after), put(at("home", ".profile"), block)
	foreign, source := put(filepath.Join(bin, "other"), "a program of the user"), put(at("project", "main.go"), "package main\n")
	older := copied(filepath.Join(bin, "marshal.20261220-010203"))
	mine := put(filepath.Join(bin, "marshal.20261220-010204"), "not a Marshal")

	// Under the name that a download has, Marshal leaves everything alone and goes on.
	named := copied(filepath.Join(bin, "marshal-"+runtime.GOOS+"-"+runtime.GOARCH))
	p, cmd, over, said := begin(named)
	if got := p.ask("/api/do", uninstall); got["status"] != "refused" || got["text"] != "Marshal did not install this program file. Delete it by hand." {
		t.Fatalf("it says %v", got)
	}
	if !there(named) || !there(older) {
		t.Fatal("removed all the same")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	ends(over, said)

	program := copied(filepath.Join(bin, "marshal"))
	p, _, over, said = begin(program)
	reports, err := filepath.Glob(filepath.Join(state, "*", "crash-*.trace"))
	if err != nil || len(reports) != 1 {
		t.Fatalf("not the one trace of this start: %q %v", reports, err)
	}
	kept := put(filepath.Join(filepath.Dir(reports[0]), "report-20261220-010203-1.json"), "{}")
	if got := p.ask("/api/do", uninstall); got["status"] != "done" {
		t.Fatalf("it says %v", got)
	}
	p.until("why the page ends", rawHas(`"removed":true`))
	ends(over, said)
	for _, path := range []string{program, older, profile, reports[0], kept} {
		if there(path) {
			t.Errorf("left: %s", path)
		}
	}
	for path, want := range map[string]string{zsh: before + after, foreign: "a program of the user", source: "package main\n", mine: "not a Marshal"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if !there(named) || !there(state) {
		t.Error("it took more than its own")
	}
	if left, err := exec.Command("grep", "-rlI", "Added by the Marshal installer", home).Output(); len(bytes.TrimSpace(left)) != 0 {
		t.Errorf("a line of the installer is left in %s %v", left, err)
	}
	if strings.Contains(said.String(), "panic") {
		t.Error(said)
	}
}
