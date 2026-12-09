//go:build !governed

package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The default edition puts no Marshal sandbox around a worker (owner's
// product decision): a worker runs the task's checks and the project's
// ordinary build and test commands itself, unattended.

// workerBuildCommands are the command prefixes a Claude worker may run
// without a person to approve them: builds, tests, formatters and
// read-only git and file listing. Each becomes a Bash(<prefix>:*) allow
// rule. Nothing here runs an arbitrary program by name or fetches one
// (no node -e, npx, pnpm dlx, bundle exec <any>, find -exec, go env -w), and
// there is no shell, network tool, git push or rm: Claude Code checks each
// part of a compound command against these rules on its own.
var workerBuildCommands = []string{
	"go build", "go test", "go vet", "go run", "go mod", "go fmt", "go generate", "go list", "gofmt", "goimports",
	"make", "just",
	"npm test", "npm run", "npm ci", "npm install", "pnpm test", "pnpm run", "pnpm install", "yarn test", "yarn run", "yarn install",
	"pytest", "python -m pytest", "python3 -m pytest", "python -m unittest", "python3 -m unittest", "tox", "ruff", "mypy",
	"cargo build", "cargo test", "cargo check", "cargo fmt", "cargo clippy", "cargo run",
	"mvn", "gradle", "./gradlew", "dotnet build", "dotnet test", "bundle exec rspec", "bundle exec rake", "rake", "rspec",
	"git status", "git diff", "git log", "git show",
	"cd", "ls", "cat", "head", "tail", "wc", "grep", "rg", "diff",
}

// claudeWorkerArgs allows Bash for the task's own check commands and the
// ordinary build and test commands through a session settings object.
func claudeWorkerArgs(r Request) []string {
	var allow []string
	for _, c := range r.Task.Checks {
		if cmd := strings.TrimSpace(c.Command); cmd != "" {
			allow = append(allow, "Bash("+cmd+")", "Bash("+cmd+":*)")
		}
	}
	for _, prefix := range workerBuildCommands {
		allow = append(allow, "Bash("+prefix+":*)")
	}
	allow = slices.Compact(allow)
	settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": allow}})
	return []string{"--settings", string(settings)}
}

const claudeWorkerNote = "Claude Code runs headlessly in acceptEdits mode. You may run the task's checks and the project's ordinary build and test commands (go test, go build, npm test, pytest, cargo test, make and the like) yourself, and you should run the task's checks before you finish. Other shell commands that need permission can be denied because nobody can approve them here. MARSHAL also runs the approved checks on your recorded result when checks are enabled. In your final reply, explain exactly what blocked you if you could not finish or made no changes. If a tool was denied, name the tool, what you tried to do, and what remains for the owner."

// codexWorkerArgs keeps Codex's workspace-write sandbox and makes the
// user's build caches writable too, so a Go, npm, pip or cargo build can
// write its cache. Network policy is unchanged.
func codexWorkerArgs() []string {
	var args []string
	for _, dir := range workerCacheDirs() {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// workerCacheDirs lists the existing user cache directories build tools
// write to: the explicit Go caches first, then the platform cache folder.
var workerCacheDirs = func() []string {
	var dirs []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || slices.Contains(dirs, dir) {
			return
		}
		dirs = append(dirs, dir)
	}
	add(os.Getenv("GOCACHE"))
	add(os.Getenv("GOMODCACHE"))
	if cache, err := os.UserCacheDir(); err == nil {
		add(cache)
	}
	home, _ := os.UserHomeDir()
	gopath := os.Getenv("GOPATH")
	if gopath == "" && home != "" {
		gopath = filepath.Join(home, "go")
	}
	if gopath != "" {
		add(filepath.Join(strings.Split(gopath, string(os.PathListSeparator))[0], "pkg", "mod"))
	}
	if home != "" {
		add(filepath.Join(home, ".npm"))
		add(filepath.Join(home, ".cargo", "registry"))
	}
	return dirs
}

// agyWorkerArgs allows the Antigravity CLI's run_command for the task's
// checks and the ordinary build and test commands, as command(...) rules
// in a session-only settings object.
func agyWorkerArgs(r Request) []string {
	var allow []string
	for _, c := range r.Task.Checks {
		if cmd := strings.TrimSpace(c.Command); cmd != "" {
			allow = append(allow, "command("+cmd+")", "command("+cmd+" *)")
		}
	}
	for _, prefix := range workerBuildCommands {
		allow = append(allow, "command("+prefix+")", "command("+prefix+" *)")
	}
	allow = slices.Compact(allow)
	settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": allow}})
	return []string{"--settings", string(settings)}
}

const agyWorkerNote = "Native agy headless execution: use file tools (view_file, replace_file_content, write_to_file) to inspect and edit the assigned files inside the runtime-assigned worktree. You may use run_command for the task's checks and the project's ordinary build and test commands (go test, go build, npm test, pytest, cargo test, make and the like), one plain command at a time without redirection or pipes, and you should run the task's checks before you finish. Other commands are denied because nobody can approve them here. Do not invoke ask_permission or ask_question, do not run startup routines or use MCP tools. Do not commit or push; MARSHAL records the file changes and also runs the acceptance commands after you finish."
