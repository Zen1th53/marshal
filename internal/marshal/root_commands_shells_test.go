//go:build linux || darwin

package marshal

import (
	"context"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Real shells run random forms of a command. Each one that starts sudo, here a
// harmless stand-in, must be seen by RunsAsRoot.
func TestRunsAsRootSeesWhatRealShellsRun(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\necho ran >> \"$MARK\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var shells []string
	for _, name := range []string{"sh", "bash", "zsh", "cat", "env", "xargs", "nice", "true", "false"} {
		path, err := exec.LookPath(name)
		if err != nil && name == "zsh" {
			t.Log("zsh is not installed: its forms are not run")
			continue
		} else if err != nil {
			t.Skipf("%s is not installed", name)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
		if name == "bash" || name == "zsh" {
			shells = append(shells, path)
		}
	}
	// PATH has nothing but these, and no shell here reads a start file that
	// could change it: the real sudo is never run.
	programs := []string{"sudo", `s"u"do`, "su\\\ndo", "$S", `"$S" a`, `$'\x73udo'`, "$(echo sudo)", "echo sudo", "echo 'a; sudo'", `echo it\'s`, "{sudo,x}", "echo $((1<<2))"}
	wrappers := []string{
		"%", "if true; then %; fi", "! %", "{ %; }", "( % )", ">f %", "2>&1 %", "A='b c' %", "env %", "bash -c '%'", "sh -c '%' x", `eval "%"`, `echo "$(%)"`,
		"false || %", "# it's\n%", "cat <<'E'\nit's\nE\n%", "cat <<E\n$(%)\nE", "bash <<E\n%\nE", "cat <<'E' | sh\n%\nE", "echo '%' | sh", "case a in a) %;; esac",
		"f(){ %; }; f", "echo x | %", "cat <(%)", "nice -n 1 %", "xargs % </dev/null", "trap '%' EXIT", "echo ${x:-$(%)}", "echo $(case a in a) %;; esac)",
		"bash <<<'%'", "% # it's", "while %; do break; done", "for i in 1; do %; done", "(%) | cat", "echo `%`",
	}
	const workers, each = 6, 100
	var wg sync.WaitGroup
	var mu sync.Mutex
	started := 0
	for w := range workers {
		work := t.TempDir()
		random := rand.New(rand.NewSource(int64(w) + 1)) // the same forms every time
		wg.Go(func() {
			for n := range each {
				command := programs[random.Intn(len(programs))]
				for range 1 + random.Intn(4) {
					command = strings.ReplaceAll(wrappers[random.Intn(len(wrappers))], "%", command)
				}
				if strings.Contains(command, "$S") {
					command = "S=sudo; export S; " + command
				}
				mark := filepath.Join(work, "mark"+strconv.Itoa(n))
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				cmd := exec.CommandContext(ctx, shells[n%len(shells)], "-c", command)
				cmd.Dir, cmd.WaitDelay = work, time.Second
				cmd.Env = []string{"PATH=" + bin, "MARK=" + mark, "HOME=" + work, "ZDOTDIR=" + work}
				_ = cmd.Run() // many of these are no valid commands
				cancel()
				if _, err := os.Stat(mark); err != nil {
					continue
				}
				seen := RunsAsRoot(command, nil)
				mu.Lock()
				started++
				mu.Unlock()
				if !seen {
					t.Errorf("not seen, and %s ran it: %q", filepath.Base(cmd.Path), command)
				}
			}
		})
	}
	wg.Wait()
	if started < workers*each/10 {
		t.Fatalf("only %d of %d commands started the stand-in", started, workers*each)
	}
	t.Logf("%d of %d commands started the stand-in", started, workers*each)
}
