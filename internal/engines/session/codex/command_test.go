package codex

import "testing"

// The shell around a command goes only when it is certain what is left.
func TestCommand(t *testing.T) {
	for whole, want := range map[string]string{
		`/bin/bash -lc "sed -i 's/\\bmust\\b/should/g' RULES.md && cat RULES.md"`: `sed -i 's/\bmust\b/should/g' RULES.md && cat RULES.md`,
		`/bin/zsh -lc 'echo '"'"'a'"'"' b'`:                                       `echo 'a' b`,
		`/bin/bash -lc 'it'\''s'`:                                                 `it's`,
		`bash -c "echo \"\$HOME\""`:                                               `echo "$HOME"`,
		"bash -lc 'a\nb'":                                                         "a\nb",
		`sh -c ls`:                                                                `ls`,
	} {
		if got := Command(whole); got != want {
			t.Errorf("%s reads %s", whole, got)
		}
	}
	for _, whole := range []string{
		`bash -lc "echo $HOME"`, "bash -lc \"echo `id`\"", `bash -lc 'ls' extra`, `bash -lc 'ls`, `bash -lc 'ls' && rm a`, `bash -lc 'ls'; rm a`,
		`bash -lc 'a'$(id)`, `bash --rcfile x -c 'ls'`, `/tmp/bash -lc 'ls'`, `git commit -m "bash -lc 'x'"`, `bash -lc ''`, "bash -lc 'ls'\nrm a", "ls -la",
	} {
		if got := Command(whole); got != whole {
			t.Errorf("%s reads %s", whole, got)
		}
	}
}
