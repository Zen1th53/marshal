package marshal

import (
	"path/filepath"
	"testing"
)

func TestDisplayDeniedCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	workerTestCommand := `"` + filepath.Join(home, "My Tools", "vmtest") + `" --local`
	for _, tc := range []struct{ name, command, want string }{
		{"credentials example", "curl --user a:b …", "curl …"},
		{"credentials finding", "curl --user alice:fixture-password --config ~/.curlrc https://example.test", "curl …"},
		{"repository path", "go test ./internal/users/...", "go test …"},
		{"option example", "git -C ~/repo log --author=x", "git …"},
		{"unicode email finding", "git -C ~/repo log --author=用户@example.test", "git …"},
		{"unicode email word", "git log 用户@example.test", "git log …"},
		{"token", "go test --token=fixture-token", "go test …"},
		{"email option", "git log --email=fixture@example.test", "git log …"},
		{"home argument", "go test " + home + "/private", "go test …"},
		{"redis", "redis-cli AUTH x", "redis-cli …"},
		{"unlisted", "curl fixture-secret", "curl …"},
		{"configured base name", "vmtest status 2 fixture-extra", "vmtest status 2 …"},
		{"quoted executable", `"$HOME/My Tools/vmtest" status`, "vmtest status …"},
		{"home executable", "~/tools/vmtest status", "vmtest status …"},
		{"quoted argument", `git "status" secret`, "git …"},
		{"option ends prefix", "git status --short fixture-secret", "git status …"},
		{"second word with dash", "git remote set-url extra", "git remote set-url …"},
		{"next command", "git\nfixture-secret", "git …"},
		{"assignment", "SECRET=fixture-value go test", "[command] …"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DisplayDeniedCommand(tc.command, workerTestCommand); got != tc.want {
				t.Errorf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDisplayDeniedCommandAllowsOnlyKnownPrograms(t *testing.T) {
	for _, program := range []string{
		"go", "git", "gofmt", "make", "npm", "pnpm", "yarn", "cargo",
		"python", "python3", "pytest", "node", "docker", "kubectl",
	} {
		t.Run(program, func(t *testing.T) {
			if got, want := DisplayDeniedCommand(program+" status 2 extra", ""), program+" status 2 …"; got != want {
				t.Errorf("summary = %q, want %q", got, want)
			}
		})
	}
	if got := DisplayDeniedCommand("vmtest status", ""); got != "vmtest …" {
		t.Errorf("unconfigured test program summary = %q", got)
	}
}
