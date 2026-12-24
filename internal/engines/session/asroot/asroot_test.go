package asroot

import "testing"

func TestRuns(t *testing.T) {
	for _, command := range []string{
		"sudo ls", "sudo -n true", "/usr/bin/sudo ls", `\sudo ls`, `s"u"do ls`, `$'\x73udo' ls`, "sudoedit /etc/hosts",
		"su -c 'ls'", "su - root", "doas ls", "pkexec ls", "/usr/bin/pkexec ls", "run0 ls",
		// Through another program.
		"env sudo ls", "env A=1 sudo ls", "command sudo ls", "exec sudo ls", "nohup sudo ls &", "time sudo ls", "echo ls | xargs sudo", "nice -n 5 sudo ls",
		"sh -c 'sudo ls'", `bash -c "cd x; sudo ls"`, "/bin/zsh -lc 'sudo ls'", `/bin/sh -c 'sh -c "su -c ls"'`, "env bash -c 'exec doas ls'", "find . -exec sudo rm {} +", "docker run x sudo ls",
		// Later in the line, or inside it.
		"cd x && sudo make install", "false || sudo ls", "ls; sudo ls", "echo hi | sudo tee /etc/x", "go build\nsudo make install", "ls & run0 ls",
		"FOO=1 sudo ls", ">/tmp/o sudo ls", "if true; then sudo ls; fi", "(sudo ls)", "echo $(sudo id)", "echo `sudo id`", "diff <(sudo cat x) y",
		// Only known when it runs, or fed to a shell.
		"S=sudo; $S ls", "$(which sudo) ls", "echo 'sudo ls' | sh", "bash <<E\nsudo ls\nE",
		// Not readable for certain.
		"echo 'open\nsudo ls", `python3 -c "import os; os.system('sudo ls')"`,
	} {
		if !Runs(command) {
			t.Errorf("not seen: %q", command)
		}
	}
	for _, command := range []string{
		"", "make install", "echo sudo", "echo sudo ls > notes", "grep sudo README.md", "man sudo", "which sudo", "command -v sudo", "sudoku --play",
		"cat sudo.txt", "./sudo.txt", "vi test_sudo.py", "cat /etc/sudoers", "ls su", "sum x",
		"ls /srv/su/notes", "/srv/su/run.sh", "cat /srv/su/a.txt | head", "find /srv/su/ -name a.txt", "bash -c 'cd /srv/su/ && ls'", "env A=1 /srv/su/run.sh",
		`git commit -m "remove sudo"`, `git commit -m "a; sudo b"`, "git log --grep sudo", `grep -rE "sudo|doas" .`, "cat > x.sh <<'E'\nsudo ls\nE",
		"/bin/zsh -lc 'grep sudo README.md'", `/bin/zsh -lc "git commit -m 'remove sudo'"`, "bash -c 'go test ./...'", "make test # no sudo here",
	} {
		if Runs(command) {
			t.Errorf("refused: %q", command)
		}
	}
	if !RunsWords([]string{"bash", "-lc", "cd x && sudo ls"}) || RunsWords([]string{"bash", "-lc", `git commit -m "remove sudo"`}) || RunsWords([]string{"echo", "a; sudo b"}) {
		t.Error("a command as a list of words is misread")
	}
}
