package marshal

import "testing"

func TestRunsAsRoot(t *testing.T) {
	wraps := func(name string) bool { return name == "env" || name == "bash" }
	for command, want := range map[string]bool{
		"sudo ls": true, "sudo -n true": true, "sudo -E make install": true, "/usr/bin/sudo ls": true, "doas ls": true,
		"cd x && sudo make install": true, "echo hi | sudo tee /etc/x": true, "FOO=1 sudo ls": true, "echo $(sudo id)": true,
		"go build\nsudo make install": true, `\sudo ls`: true,
		"": false, "echo sudo": false, "grep sudo README.md": false, "man sudo": false, "sudoku --play": false,
		"cat /etc/sudoers": false, "ssh host uptime": false, "make install": false,
	} {
		if got := RunsAsRoot(command, nil); got != want {
			t.Errorf("RunsAsRoot(%q) = %t", command, got)
		}
		if got := RunsAsRoot(command, wraps); got != want {
			t.Errorf("RunsAsRoot(%q) with wrappers = %t", command, got)
		}
	}
	for _, command := range []string{"env A=1 sudo ls", "bash -c 'sudo ls'", `bash -lc "cd x; sudo ls"`} {
		if !RunsAsRoot(command, wraps) {
			t.Errorf("wrapped %q was not seen", command)
		}
	}
}
