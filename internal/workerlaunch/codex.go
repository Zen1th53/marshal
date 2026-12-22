package workerlaunch

import (
	"crypto/rand"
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
func codexOuterSandbox(goos string, command, env []string, dir string) ([]string, string, string, error) {
	if goos != "darwin" || len(command) == 0 {
		return command, "", "", nil
	}
	binary := 0
	// A launch may start with env -u NAME ... [NAME=value ...] codex.
	if filepath.Base(command[0]) == "env" {
		binary++
		for binary < len(command) {
			if command[binary] == "-u" && binary+1 < len(command) {
				env = append(append([]string(nil), env...), command[binary+1]+"=")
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
		return command, "", "", nil
	}
	args := command[binary+1:]
	adjusted := append([]string(nil), command[:binary+1]...)
	adjusted = append(adjusted, "-c", `sandbox_mode="danger-full-access"`)
	planner, readOnly, workspaceWrite := false, false, false
	var cd string
	var additionalRoots []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			adjusted = append(adjusted, args[i:]...)
			break
		}
		key, value, inline := strings.Cut(arg, "=")
		if attached, ok := strings.CutPrefix(arg, "-C"); ok && attached != "" {
			key, value, inline = "-C", strings.TrimPrefix(attached, "="), true
		}
		switch key {
		case "-C", "--cd", "--add-dir":
			adjusted = append(adjusted, arg)
			if !inline {
				if i+1 == len(args) {
					return nil, "", "", fmt.Errorf("missing Codex option value for %s", key)
				}
				i++
				value = args[i]
				adjusted = append(adjusted, value)
			}
			if key == "--add-dir" {
				additionalRoots = append(additionalRoots, value)
			} else {
				cd = value
			}
		case "-s", "--sandbox", "-c", "--config":
			if !inline {
				if i+1 == len(args) {
					return nil, "", "", fmt.Errorf("missing Codex option value for %s", key)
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
		return command, "", "", nil
	}
	if cd != "" {
		dir = codexResolvePath(dir, cd)
	}
	profile, temp, err := codexFilesystemProfile(env, dir, additionalRoots, planner, readOnly || planner)
	if err != nil {
		return nil, "", "", err
	}
	prefix := adjusted[:binary]
	if binary == 0 {
		prefix = []string{"/usr/bin/env"}
	}
	return append(append(prefix[:len(prefix):len(prefix)], "TMPDIR="+temp), adjusted[binary:]...), profile, temp, nil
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
	path := filepath.Clean(args[1])
	if path != args[1] || !filepath.IsAbs(path) {
		return ""
	}
	workerSockets.Lock()
	identity, registered := workerSockets.identities[path], workerSockets.scoped[path]
	workerSockets.Unlock()
	if registered != "" {
		if info, err := os.Lstat(registered); err == nil && os.SameFile(info, identity) {
			return registered
		}
	}
	return ""
}

func codexResolvePath(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

// Canonicalize an additional root even when Codex will create it later.
func codexAdditionalRoot(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !os.IsNotExist(err) || path == filepath.Dir(path) {
		return resolved, err
	}
	parent, err := codexAdditionalRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func codexFilesystemProfile(env []string, dir string, additionalRoots []string, planner, readOnly bool) (string, string, error) {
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
	roots := []string{root}
	for _, path := range additionalRoots {
		canonical, err := codexAdditionalRoot(codexResolvePath(root, path))
		if err != nil {
			return "", "", err
		}
		roots = append(roots, canonical)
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
	// Keep IP networking available for Codex model traffic. Without the inner
	// sandbox, Codex tools share that access under the outer profile.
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
	}
	if !readOnly {
		for _, path := range roots {
			profile += darwinFileRule("allow file-write*", path)
		}
	}
	if codexHome != "" {
		// A project-local Codex home must still be limited to known paths.
		profile += darwinFileRule("deny file-write*", codexHome)
		for _, name := range []string{"sessions", "archived_sessions", "log", "shell_snapshots", "tmp", "thread-writer-locks"} {
			profile += darwinFileRule("allow file-write*", filepath.Join(codexHome, name))
		}
		for _, name := range []string{"history.jsonl", "session_index.jsonl", "session_index.jsonl.lock", "rollout-maintenance.lock"} {
			profile += "(allow file-write* (literal " + strconv.Quote(filepath.Join(codexHome, name)) + "))"
		}
		sqlite := "^" + regexp.QuoteMeta(codexHome) + `/(state|logs|goals|memories|queue)_[0-9]+[.]sqlite(-wal|-shm|-journal)?$`
		profile += "(allow file-write* (regex " + strconv.Quote(sqlite) + "))"
	}
	if readOnly {
		for _, path := range roots {
			profile += darwinFileRule("deny file-write*", path)
		}
	}
	if codexHome != "" {
		// Codex 0.171 creates a six-character .auth- sibling before
		// renaming it over auth.json. Seatbelt lacks counted repetition.
		profile += "(allow file-write* (literal " + strconv.Quote(filepath.Join(codexHome, "auth.json")) + "))"
		authTemp := "^" + regexp.QuoteMeta(codexHome) + `/[.]auth-` + strings.Repeat("[A-Za-z0-9]", 6) + "$"
		profile += "(allow file-write* (regex " + strconv.Quote(authTemp) + "))"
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
		for _, path := range []string{
			"state.db", "state.db-wal", "state.db-shm", "state.db-journal",
			"host-journal.db", "host-journal.db-wal", "host-journal.db-shm", "host-journal.db-journal", "host-journal.db.lock",
			"knowledge", "backups", "architecture", "attempts",
		} {
			profile += darwinFileRule("deny file-read* file-write*", statepath.Path(root, path))
		}
	}
	for _, root := range roots {
		for _, name := range []string{".git", ".codex", ".agents", ".aws"} {
			path := filepath.Join(root, name)
			profile += darwinFileRule("deny file-write*", path)
			if target, err := filepath.EvalSymlinks(path); err == nil && target != path {
				profile += darwinFileRule("deny file-write*", target)
			}
		}
		for path := root; ; path = filepath.Dir(path) {
			profile += "(deny file-write-unlink (literal " + strconv.Quote(path) + "))"
			if path == filepath.Dir(path) {
				break
			}
		}
	}
	temp, err := codexTemporaryDirectory(root, planner)
	if err != nil {
		return "", "", err
	}
	return profile + darwinFileRule("allow file-write*", temp), temp, nil
}

func codexTemporaryDirectory(root string, planner bool) (string, error) {
	if !planner {
		parent, err := filepath.EvalSymlinks(os.TempDir())
		if err != nil {
			return "", err
		}
		temp, err := os.MkdirTemp(parent, "codex-tmp-")
		if err != nil {
			return "", fmt.Errorf("create private Codex TMPDIR: %w", err)
		}
		return temp, nil
	}

	parent := statepath.Path("", "marshal")
	tempParent := filepath.Clean(filepath.Join(root, parent))
	if err := statepath.CheckPath(root, tempParent); err != nil {
		return "", err
	}
	project, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer project.Close()
	if err := project.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	canonicalParent, err := filepath.EvalSymlinks(tempParent)
	if err != nil {
		return "", err
	}
	if canonicalParent != tempParent {
		return "", fmt.Errorf("aliased planner temporary directory parent %q", tempParent)
	}
	for {
		name := filepath.Join(parent, "codex-tmp-"+rand.Text())
		err := project.Mkdir(name, 0700)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create private Codex TMPDIR: %w", err)
		}
		return filepath.Join(root, name), nil
	}
}

func darwinFileRule(operation, path string) string {
	return "(" + operation + " (literal " + strconv.Quote(path) + ") (subpath " + strconv.Quote(path) + "))"
}

func codexScratchCleanup(path string) func() {
	return func() {
		if path == "" {
			return
		}
		clean := filepath.Clean(path)
		name := filepath.Base(clean)
		if !filepath.IsAbs(clean) || !strings.HasPrefix(name, "codex-tmp-") || strings.Contains(name, "..") {
			return
		}
		dir, err := os.OpenRoot(filepath.Dir(clean))
		if err != nil {
			return
		}
		defer dir.Close()
		_ = dir.RemoveAll(name)
	}
}
