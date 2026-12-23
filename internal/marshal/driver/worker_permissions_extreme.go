//go:build !governed

package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The default edition puts no Marshal sandbox around a worker (owner's
// product decision): a worker runs the task's checks and the project's
// ordinary build and test commands itself, unattended.

// workerBuildCommands are the command prefixes a Claude or agy worker may
// run without a person to approve them: builds, tests, formatters and
// read-only git and file listing. Each becomes a Bash(<prefix>:*) (Claude)
// or command(<prefix> *) (agy) allow rule.
//
// This list is a convenience so an unattended worker can build and test,
// not a security boundary: the default edition has no sandbox around a
// worker (owner's decision), and several entries run project code by
// design: make, just, npm run, pnpm run, yarn run, go run, go generate,
// go test, cargo run, pytest, tox, rake and the like execute whatever the
// project's files say. What the list leaves out is what runs a program
// named on the command line or fetched for the purpose (node -e, npx,
// pnpm dlx, bundle exec <any>, find -exec, xargs, rg --pre), a shell, a
// network tool, git push and rm. Claude Code checks each part of a
// compound command against these rules on its own. The rules match a
// prefix and cannot exclude a flag: `git diff/log/show --output=<file>`
// writes that file, which the prefix rule still allows. Only specific
// test-runner forms are built in. Owners can add bare node, npx or php
// per project through worker-allow-commands.
var workerBuildCommands = []string{
	"go build", "go test", "go vet", "go run", "go mod", "go fmt", "go generate", "go list", "gofmt", "goimports",
	"make", "just",
	"npx vitest", "npx jest", "npx playwright test", "npx tsc", "node --test",
	"composer install", "composer test", "composer run", "vendor/bin/phpunit", "php vendor/bin/phpunit",
	"npm test", "npm run", "npm ci", "npm install", "pnpm test", "pnpm run", "pnpm install", "yarn test", "yarn run", "yarn install",
	"pytest", "python -m pytest", "python3 -m pytest", "python -m unittest", "python3 -m unittest", "tox", "ruff", "mypy",
	"cargo build", "cargo test", "cargo check", "cargo fmt", "cargo clippy", "cargo run",
	"mvn", "gradle", "./gradlew", "dotnet build", "dotnet test", "bundle exec rspec", "bundle exec rake", "rake", "rspec",
	"git status", "git diff", "git log", "git show",
	"cd", "ls", "cat", "head", "tail", "wc", "grep", "diff",
}

// literalCheck reports whether a check command may be allow-listed as one
// exact literal rule. A check with a wildcard, a compound or a substitution is
// run via a dedicated script when possible.
func literalCheck(cmd string) bool {
	if cmd == "" || strings.ContainsAny(cmd, "*?\n\r;|`") {
		return false
	}
	return !strings.Contains(cmd, "$(") && !strings.Contains(cmd, "&&")
}

// claudeWorkerArgs allows Bash for the task's own check commands and the
// ordinary build and test commands through a session settings object.
func claudeWorkerArgs(r Request) []string {
	var allow []string
	for _, c := range r.Task.Checks {
		if cmd := strings.TrimSpace(c.Command); cmd != "" && literalCheck(cmd) {
			commands := []string{cmd}
			if r.Manual {
				// Every spelling of the check's program, like the test command.
				home, _ := os.UserHomeDir()
				if forms := marshal.WorkerTestCommandForms(cmd, home); len(forms) != 0 {
					commands = append(commands, forms...)
				}
			}
			for _, command := range commands {
				if literalCheck(command) {
					allow = append(allow, "Bash("+command+")")
				}
			}
		}
	}
	if r.WorkerTestCommand != "" {
		commands := []string{r.WorkerTestCommand}
		if r.Manual {
			// Expanded absolute form, saved ~ spelling and $HOME spelling, like agy.
			home, _ := os.UserHomeDir()
			if forms := marshal.WorkerTestCommandForms(r.WorkerTestCommand, home); len(forms) != 0 {
				commands = forms
			}
		}
		for _, command := range commands {
			allow = append(allow, "Bash("+command+":*)")
		}
	}
	for _, prefix := range workerBuildCommands {
		allow = append(allow, "Bash("+prefix+":*)")
	}
	if r.Manual {
		// Reading is limited to the worktree by path; a leading "//" marks an absolute path.
		if tree := filepath.Clean(r.Worktree); filepath.IsAbs(tree) && filepath.Dir(tree) != tree {
			allow = append(allow, "Read(/"+filepath.ToSlash(tree)+"/**)")
		}
		allow = append(allow, "Bash(pwd)")
		// Read-only git against the worktree by directory: ".", the absolute
		// path, the symlink-resolved path, and the ~ and $HOME spellings.
		if tree := filepath.Clean(r.Worktree); filepath.IsAbs(tree) && filepath.Dir(tree) != tree {
			dirs := []string{".", tree}
			if resolved, err := filepath.EvalSymlinks(tree); err == nil && resolved != tree {
				dirs = append(dirs, resolved)
			}
			if home, _ := os.UserHomeDir(); home != "" {
				home = filepath.Clean(home)
				for _, d := range slices.Clone(dirs[1:]) {
					if rel, err := filepath.Rel(home, d); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
						dirs = append(dirs, "~/"+filepath.ToSlash(rel), "$HOME/"+filepath.ToSlash(rel))
					}
				}
			}
			for _, d := range dirs {
				if strings.ContainsAny(d, unsafeShellPath) {
					continue
				}
				for _, sub := range []string{"status", "diff", "log", "show"} {
					allow = append(allow, "Bash(git -C "+d+" "+sub+":*)")
				}
			}
		}
	}
	for _, prefix := range r.WorkerAllowCommands {
		allow = append(allow, "Bash("+prefix+":*)")
	}
	for _, cmd := range r.CheckScripts {
		if cmd != "" {
			allow = append(allow, "Bash("+cmd+")")
		}
	}
	return claudeSettings(r, allow)
}

// claudeManualShellNote is added for a Manual worker only: Claude's CLI checks
// each part of a compound command and cd and $(...) are not allowed.
const claudeManualShellNote = "Run one command per Bash call: never cd, and never use ;, &&, pipes or $(...), because each part of a compound is checked and cd and command substitution are not allowed. Read files with the Read tool, not cat, sed or head. Run git as plain `git status --short`, `git diff`, `git log` or `git show`; your working directory is already the worktree."

const claudeWorkerNote = "Claude Code runs headlessly in acceptEdits mode. You may run the task's checks and the project's ordinary build and test commands (go test, go build, npm test, pytest, cargo test, make and the like) yourself, and you should run the task's checks before you finish. Build with the output sent to /dev/null (Go: go build -o /dev/null ./...) and never leave a build output in the worktree. Other shell commands that need permission can be denied because nobody can approve them here. MARSHAL also runs the approved checks on your recorded result when checks are enabled. In your final reply, explain exactly what blocked you if you could not finish or made no changes. If a tool was denied, name the tool, what you tried to do, and what remains for the owner."

// codexWorkerArgs keeps Codex's workspace-write sandbox and makes the
// build tools' own cache folders writable too, so a Go, npm, pip, uv or
// cargo build can write its cache. Never the whole user cache folder or the
// home folder. Network policy is unchanged. It also gives the worker its plan
// tool, which newer versions of Codex leave out: the Board shows that list.
func codexWorkerArgs() []string {
	args := []string{"-c", "tools.update_plan.enabled=true"}
	for _, dir := range workerCacheDirs() {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// workerCacheDirs lists the existing cache directories of the build tools a
// worker runs: the Go build and module caches, the npm cache, cargo's
// registry and git checkouts, and the pip and uv caches. Each one only if
// it exists; the user cache folder itself and the home folder never.
var workerCacheDirs = func() []string {
	home, _ := os.UserHomeDir()
	userCache, _ := os.UserCacheDir()
	var dirs []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if dir == "/" || home != "" && dir == filepath.Clean(home) || userCache != "" && dir == filepath.Clean(userCache) {
			return
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || slices.Contains(dirs, dir) {
			return
		}
		dirs = append(dirs, dir)
	}
	inCache := func(name string) string {
		if userCache == "" {
			return ""
		}
		return filepath.Join(userCache, name)
	}
	inHome := func(parts ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, parts...)...)
	}
	// Go: the build cache and the module cache.
	if v := os.Getenv("GOCACHE"); v != "" {
		add(v)
	} else {
		add(inCache("go-build"))
	}
	if v := os.Getenv("GOMODCACHE"); v != "" {
		add(v)
	} else {
		gopath := os.Getenv("GOPATH")
		if gopath == "" {
			gopath = inHome("go")
		}
		if gopath != "" {
			add(filepath.Join(strings.Split(gopath, string(os.PathListSeparator))[0], "pkg", "mod"))
		}
	}
	// npm.
	add(os.Getenv("npm_config_cache"))
	add(inHome(".npm"))
	// cargo: downloaded crates and git dependencies.
	cargo := os.Getenv("CARGO_HOME")
	if cargo == "" {
		cargo = inHome(".cargo")
	}
	if cargo != "" {
		add(filepath.Join(cargo, "registry"))
		add(filepath.Join(cargo, "git"))
	}
	// pip and uv.
	add(os.Getenv("PIP_CACHE_DIR"))
	add(inCache("pip"))
	add(os.Getenv("UV_CACHE_DIR"))
	add(inCache("uv"))
	add(inHome(".cache", "uv"))
	return dirs
}

// agyWorkerArgs allows the Antigravity CLI's run_command for the task's
// checks and the ordinary build and test commands, as command(...) rules
// in a session-only settings object.
func agyWorkerArgs(r Request) []string {
	var allow []string
	for _, c := range r.Task.Checks {
		if cmd := strings.TrimSpace(c.Command); cmd != "" && literalCheck(cmd) {
			allow = append(allow, "command("+cmd+")")
		}
	}
	if r.WorkerTestCommand != "" {
		allow = append(allow, "command("+r.WorkerTestCommand+" *)")
		if r.Manual {
			home, _ := os.UserHomeDir()
			for _, command := range marshal.WorkerTestCommandForms(r.WorkerTestCommand, home) {
				if command != r.WorkerTestCommand {
					allow = append(allow, "command("+command+" *)")
				}
			}
		}
	}
	for _, prefix := range workerBuildCommands {
		allow = append(allow, "command("+prefix+")")
		if r.Manual && (prefix == "git log" || prefix == "git show") {
			// These commands accept --output, so Manual allows only the bare forms.
			continue
		}
		allow = append(allow, "command("+prefix+" *)")
	}
	if r.Manual {
		allow = append(allow, "command(pwd)", "command(pwd *)")
		// Exact rules exclude branch mutations and diff/log output files.
		allow = append(allow,
			"command(git branch)", "command(git branch -a)", "command(git branch -r)",
			"command(git -C . diff)", "command(git -C . log)",
		)
		prefixes := []string{"git branch --list", "git branch --show-current", "git grep", "git -C . status", "git rev-parse", "git ls-files", "git show-ref"}
		for _, prefix := range prefixes {
			allow = append(allow, "command("+prefix+")", "command("+prefix+" *)")
		}
		if tree := filepath.Clean(r.Worktree); filepath.IsAbs(tree) && filepath.Dir(tree) != tree {
			dir := filepath.ToSlash(tree) + "/"
			allow = append(allow, "read_file("+dir+")", "write_file("+dir+")")
		}
	}
	for _, prefix := range r.WorkerAllowCommands {
		allow = append(allow, "command("+prefix+")", "command("+prefix+" *)")
	}
	for _, cmd := range r.CheckScripts {
		if cmd != "" {
			allow = append(allow, "command("+cmd+")")
		}
	}
	for _, d := range r.WorkerReadDirs {
		allow = append(allow, "read_file("+filepath.ToSlash(d)+"/)")
	}
	return agySettings(r, allow)
}

const agyWorkerNote = "Native agy headless execution: use file tools (view_file, replace_file_content, write_to_file) to inspect and edit the assigned files inside the runtime-assigned worktree. You may use run_command for the task's checks and the project's ordinary build and test commands (go test, go build, npm test, pytest, cargo test, make and the like), one plain command at a time without redirection or pipes (build with the output sent to /dev/null, for Go go build -o /dev/null ./..., and never leave a build output in the worktree), and you should run the task's checks before you finish. Other commands are denied because nobody can approve them here. Do not invoke ask_permission or ask_question, do not run startup routines or use MCP tools. Do not commit or push; MARSHAL records the file changes and also runs the acceptance commands after you finish."
