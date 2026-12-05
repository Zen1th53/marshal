package workerlaunch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// codexOuterSandbox runs only while constructing the Seatbelt envelope.
// Seatbelt can reject sandbox_apply in the confined child. The outer profile
// remains in force for Codex and every tool it starts, including escalated
// commands. Carry Marshal's explicit filesystem modes into that profile before selecting
// Codex's no-inner-sandbox mode. Linux and unwrapped launches keep their argv.
func codexOuterSandbox(goos string, command, env []string, dir string) ([]string, string, error) {
	if goos != "darwin" || len(command) == 0 {
		return command, "", nil
	}
	binary := 0
	// The tmux chat launches with env -u NAME ... [NAME=value ...] codex.
	if filepath.Base(command[0]) == "env" {
		binary++
		for binary < len(command) {
			if command[binary] == "-u" {
				binary += 2
			} else if strings.Contains(command[binary], "=") {
				env = append(append([]string(nil), env...), command[binary])
				binary++
			} else {
				break
			}
		}
	}
	if binary >= len(command) || filepath.Base(command[binary]) != "codex" {
		return command, "", nil
	}
	args := command[binary+1:]
	adjusted := append([]string(nil), command[:binary+1]...)
	adjusted = append(adjusted, "-c", `sandbox_mode="danger-full-access"`)
	planner, readOnly, workspaceWrite := false, false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			adjusted = append(adjusted, args[i:]...)
			break
		}
		key, value, inline := strings.Cut(arg, "=")
		switch key {
		case "-s", "--sandbox", "-c", "--config":
			if !inline {
				if i+1 == len(args) {
					return nil, "", fmt.Errorf("missing Codex option value for %s", key)
				}
				i++
				value = args[i]
			}
			if key == "-s" || key == "--sandbox" {
				readOnly = readOnly || value == "read-only"
				workspaceWrite = workspaceWrite || value == "workspace-write"
				continue
			}
			config, setting, _ := strings.Cut(value, "=")
			switch strings.TrimSpace(config) {
			case "sandbox_mode":
				mode := strings.Trim(strings.TrimSpace(setting), `"'`)
				readOnly = readOnly || mode == "read-only"
				workspaceWrite = workspaceWrite || mode == "workspace-write"
				continue
			case "default_permissions":
				planner = planner || strings.Trim(strings.TrimSpace(setting), `"'`) == "marshal_planner"
				continue
			}
			if strings.HasPrefix(config, "permissions.marshal_planner.") {
				continue
			}
			adjusted = append(adjusted, key, value)
		case "--full-auto", "--approve-for-me":
			// These select workspace-write in Codex, overriding sandbox_mode.
			workspaceWrite = true
			if key == "--approve-for-me" {
				adjusted = append(adjusted, "-c", `approval_policy="on-request"`, "-c", `approvals_reviewer="auto_review"`)
			}
		default:
			adjusted = append(adjusted, arg)
		}
	}
	if !planner && !readOnly && !workspaceWrite {
		return command, "", nil
	}
	profile, temp, err := codexFilesystemProfile(env, dir, planner, readOnly || planner)
	if err != nil {
		return nil, "", err
	}
	prefix := adjusted[:binary]
	if binary == 0 {
		prefix = []string{"/usr/bin/env"}
	}
	return append(append(prefix[:len(prefix):len(prefix)], "TMPDIR="+temp), adjusted[binary:]...), profile, nil
}

// codexMCPRelay returns only the registered, launch-specific endpoint.
// Paths named by the user or by project config grant no socket access.
func codexMCPRelay(argv []string) string {
	const prefix = "mcp_servers.marshal.args="
	var args []string
	for _, arg := range argv {
		if arg == "--" {
			break
		}
		if value, ok := strings.CutPrefix(arg, prefix); ok {
			args = nil
			if json.Unmarshal([]byte(value), &args) != nil {
				return ""
			}
		}
	}
	if len(args) != 2 || args[0] != "-U" {
		return ""
	}
	path := args[1]
	workerSockets.Lock()
	identity, scoped := workerSockets.identities[path], workerSockets.scoped[path]
	workerSockets.Unlock()
	if scoped {
		if info, err := os.Lstat(path); err == nil && os.SameFile(info, identity) {
			return path
		}
	}
	return ""
}

func codexFilesystemProfile(env []string, dir string, planner, readOnly bool) (string, string, error) {
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return "", "", err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", err
	}
	home, codexHome := "", ""
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "HOME":
			home = value
		case "CODEX_HOME":
			codexHome = value
		}
	}
	if codexHome == "" && home != "" {
		codexHome = filepath.Join(home, ".codex")
	}
	profile := "(deny file-write*)(allow file-write-data (literal \"/dev/null\")(literal \"/dev/tty\"))"
	if codexHome != "" {
		// Codex stores its rollouts, TUI logs, shell snapshots and arg0 helpers
		// in dedicated directories. Match only its known top-level state files.
		codexHome = filepath.Clean(codexHome)
		if !filepath.IsAbs(codexHome) || codexHome == "/" {
			return "", "", fmt.Errorf("invalid Codex home directory %q", codexHome)
		}
		if canonical, err := filepath.EvalSymlinks(codexHome); err == nil {
			codexHome = canonical
		}
		if codexHome == "/" {
			return "", "", fmt.Errorf("invalid Codex home directory %q", codexHome)
		}
		for _, name := range []string{"sessions", "archived_sessions", "log", "shell_snapshots", "tmp"} {
			profile += darwinFileRule("allow file-write*", filepath.Join(codexHome, name))
		}
		for _, name := range []string{"history.jsonl", "session_index.jsonl", "session_index.jsonl.lock", "rollout-maintenance.lock"} {
			profile += "(allow file-write* (literal " + strconv.Quote(filepath.Join(codexHome, name)) + "))"
		}
		sqlite := "^" + regexp.QuoteMeta(codexHome) + `/(state|logs|goals|memories|queue)_[0-9]+[.]sqlite(-wal|-shm|-journal)?$`
		profile += "(allow file-write* (regex " + strconv.Quote(sqlite) + "))"
	}
	// Apply the project denial after the runtime directories, which may
	// contain the checkout.
	if readOnly {
		profile += darwinFileRule("deny file-write*", root)
	} else {
		profile += darwinFileRule("allow file-write*", root)
		for _, name := range []string{".git", ".codex", ".agents"} {
			profile += darwinFileRule("deny file-write*", filepath.Join(root, name))
		}
	}
	if planner {
		// Both chat transports publish the same pack, draft and ready marker.
		// Allow the pack directories themselves so the planner can recreate
		// them after the watcher takes a draft.
		pack := statepath.Path(root, "marshal", "plan")
		tasks := filepath.Join(pack, "tasks")
		proposals := statepath.Path(root, "proposals")
		for _, path := range []string{pack, tasks, proposals} {
			if err := statepath.CheckPath(root, path); err != nil {
				return "", "", err
			}
			profile += "(allow file-write-create (literal " + strconv.Quote(path) + "))"
		}
		for _, path := range []string{
			filepath.Join(pack, "REQUIREMENTS.md"), filepath.Join(pack, "00_INDEX.md"),
			statepath.Path(root, "marshal", "plan-draft.json"), statepath.Path(root, "marshal", "plan-draft.json.ready"),
		} {
			if err := statepath.CheckPath(root, path); err != nil {
				return "", "", err
			}
			profile += "(allow file-write* (literal " + strconv.Quote(path) + "))"
		}
		// File proposals are published by renaming from the private TMPDIR.
		// The MCP relay has its own endpoint and needs no spool write grant.
		for _, pattern := range []string{
			"^" + regexp.QuoteMeta(tasks) + `/[-A-Za-z0-9._]+[.]md$`,
			"^" + regexp.QuoteMeta(proposals) + `/[^/]+[.]json$`,
		} {
			profile += "(allow file-write* (regex " + strconv.Quote(pattern) + "))"
		}
		for _, path := range []string{"state.db", "state.db-wal", "state.db-shm", "state.db-journal", "knowledge", "backups", "architecture"} {
			profile += darwinFileRule("deny file-read* file-write*", statepath.Path(root, path))
		}
	}
	// A project-local Codex home can also fall under a project write grant.
	if codexHome != "" {
		for _, name := range []string{"config.toml", "auth.json", "gateway_oauth.json", "secrets"} {
			profile += darwinFileRule("deny file-write*", filepath.Join(codexHome, name))
		}
	}
	for path := root; ; path = filepath.Dir(path) {
		profile += "(deny file-write-unlink (literal " + strconv.Quote(path) + "))"
		if path == filepath.Dir(path) {
			break
		}
	}
	tempParent := os.TempDir()
	if planner {
		tempParent = statepath.Path(root, "marshal")
		if err := statepath.CheckPath(root, tempParent); err != nil {
			return "", "", err
		}
		if err := os.MkdirAll(tempParent, 0700); err != nil {
			return "", "", err
		}
	}
	canonicalParent, err := filepath.EvalSymlinks(tempParent)
	if err != nil {
		return "", "", err
	}
	if planner && canonicalParent != tempParent {
		return "", "", fmt.Errorf("aliased planner temporary directory parent %q", tempParent)
	}
	temp, err := os.MkdirTemp(canonicalParent, "codex-tmp-")
	if err != nil {
		return "", "", fmt.Errorf("create private Codex TMPDIR: %w", err)
	}
	return profile + darwinFileRule("allow file-write*", temp), temp, nil
}

func darwinFileRule(operation, path string) string {
	return "(" + operation + " (subpath " + strconv.Quote(path) + "))"
}
