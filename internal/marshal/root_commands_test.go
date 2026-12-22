package marshal

import "testing"

func TestRunsAsRoot(t *testing.T) {
	wraps := func(name string) bool { return name == "docker" }
	for _, command := range []string{
		"sudo ls", "sudo -n true", "/usr/bin/sudo ls", "doas ls", `\sudo ls`, "sudoedit /etc/hosts",
		"su -c 'ls'", "su - root", "pkexec ls", "run0 ls", "/usr/bin/pkexec ls",
		"cd x && sudo make install", "echo hi | sudo tee /etc/x", "FOO=1 sudo ls", "go build\nsudo make install", "ls & sudo ls",
		// Words of the shell itself.
		"if true; then sudo apt install x; fi", "if sudo true; then ls; fi", "if a; then b; elif sudo c; then d; else sudo e; fi",
		"for i in 1; do sudo ls; done", "for s in sudo; do $s ls; done", "until sudo ls; do sleep 1; done",
		"! sudo ls", "while ! sudo ls; do sleep 1; done", "coproc sudo ls", "coproc X { sudo ls; }", "case x in x) sudo ls;; esac",
		"(sudo ls)", "{ sudo ls; }", "f(){ sudo ls; }; f", "function f { sudo ls; }; f", "true; and sudo ls",
		// Redirections and assignments before the program.
		">/tmp/o sudo ls", "> /tmp/o sudo ls", "2>&1 sudo ls", "&>f sudo ls", "<in 2>>err sudo ls", "{fd}>x sudo ls", "<<<x sudo ls",
		`A="b c" sudo ls`, "A=$(date) sudo ls", "P+=:/x sudo ls", "A[0]=x/y sudo ls",
		// The name in pieces.
		`s"u"do ls`, "su\\\ndo ls", `s\udo ls`, `'sudo' ls`, `$'sudo' ls`, `$'\x73udo' ls`, `$'\163udo' ls`, `$"sudo" ls`, "su${x}do ls",
		"{sudo,ls}", "/usr/bin/sud? ls", "/usr/bin/[s]udo ls", "=sudo ls",
		// A name made at run time.
		"S=sudo; $S ls", "S=/usr/bin/sudo; $S ls", `S="sudo -n"; ${S} ls`, "$(which sudo) ls", "`which sudo` ls", "$SUDO make install", `"$(command -v sudo)" ls`,
		"S=sudo; env $S ls", "S=sudo; timeout -k 5 5 $S ls", "S='su'do; if x; then $S ls; fi",
		// Substitutions run wherever they are.
		"echo $(sudo id)", "echo `sudo id`", `echo "$(if x; then sudo id; fi)"`, "diff <(sudo cat x) y", "echo $(case a in a) ! sudo ls;; esac)", "echo $(case a in a) ls;; esac) $(! sudo ls)", "tee >(! sudo cat)", "echo ${x:-$(! sudo id)}", "echo $((1 + $(! sudo id)))",
		// Programs that run another one.
		"env A=1 sudo ls", "bash -c 'sudo ls'", `bash -lc "cd x; sudo ls"`, `sh -c 'if x; then s"u"do ls; fi'`, "bash -c A=1 sudo id", "/bin/sh -c 'sh -c \"sudo ls\"'",
		"/bin/zsh -lc 'if x; then sudo ls; fi'", "/bin/zsh -lc 'S=sudo; $S ls'", `/bin/zsh -lc "echo 's\"u\"do' | sh"`, "bash -l -c 'sudo ls'", "bash -c 'ls' && sudo ls", "bash -c 'ls' sudo",
		"command sudo ls", "builtin command sudo ls", "exec sudo ls", "nice -n 5 sudo ls", "time sudo ls", "nohup sudo ls &", "echo ls | xargs sudo", "eval 'sudo ls'", `eval "su""do ls"`,
		"find . -exec sudo rm {} +", "trap 'sudo ls' EXIT", "alias s=sudo", "docker run x sudo ls", "timeout 5 su -c ls",
		// Text that a shell runs.
		"bash <<<'sudo ls'", "echo 'sudo ls' | sh", `echo 's"u"do ls' | sh`, `bash <<<'s"u"do ls'`, "bash <<E\ns\"u\"do ls\nE", "echo sudo ls | env bash", "bash <<E\nsudo ls\nE", "cat <<E | bash\necho; if x; then sudo ls; fi\nE", "bash <(echo sudo ls)",
		"cat <<E\n$(! sudo ls)\nE", "cat <<E > x.sh\nsudo ls\nE\nsh x.sh",
		// Quotes in comments and texts hide nothing after them.
		"# it's ok\nif x; then sudo ls; fi\n# it's", "cat <<'E'\nit's\nE\n! sudo ls", "echo it\\'s; ! sudo ls; echo it\\'s", "echo $(( 1 << 2 ))\n! sudo ls", "echo 'open\nsudo ls",
	} {
		if !RunsAsRoot(command, wraps) {
			t.Errorf("not seen: %q", command)
		}
	}
	for _, command := range []string{
		"", "make install", "echo sudo", "echo sudo ls > notes", "echo x > sudo", "grep sudo README.md", "man sudo", "which sudo", "sudoku --play",
		"cat sudo.txt", "./sudo.txt", "vi test_sudo.py", "cat /etc/sudoers", "ssh host uptime", "ls su", "sum x", "sudo.txt",
		`git commit -m "sudo"`, `git commit -m "a; sudo b"`, "git commit -F - <<'E'\nRefuse it\n\nsudo is refused, if sudo is typed\nE", "git log --grep sudo",
		`grep -rE "sudo|doas" .`, "rg 'x|sudo' | head -5", "command -v sudo", "if command -v sudo >/dev/null; then echo yes; fi",
		"$(go env GOPATH)/bin/lint run", "$CC -o x x.c", "bash -c 'go test ./...'", "bash test.sh 2>&1 | grep sudo", "grep -rl sudo . | xargs sed -n 1p",
		"cat > x.sh <<'E'\nsudo ls\nE", "/bin/zsh -lc 'grep sudo README.md'", `/bin/zsh -lc "git commit -m 'a; sudo b'"`, "/bin/zsh -lc 'go test -run sudo ./...'", "bash -lc 'man sudo'",
		"make test # no sudo here", "what's sudo", "printf '%s\\n' \"$x\" sudo", "[ -f sudo ] && echo sudo",
	} {
		if RunsAsRoot(command, wraps) {
			t.Errorf("refused: %q", command)
		}
	}
}
