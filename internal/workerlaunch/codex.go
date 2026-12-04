package workerlaunch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
		return adjusted, "", nil
	}
	profile, err := codexFilesystemProfile(env, dir, planner, readOnly || planner)
	return adjusted, profile, err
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

func codexFilesystemProfile(env []string, dir string, planner, readOnly bool) (string, error) {
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return "", err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	home, codexHome, temp := "", "", ""
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		switch key {
		case "HOME":
			home = value
		case "CODEX_HOME":
			codexHome = value
		case "TMPDIR":
			temp = value
		}
	}
	if codexHome == "" && home != "" {
		codexHome = filepath.Join(home, ".codex")
	}
	if temp == "" {
		temp = os.TempDir()
	}
	profile := "(deny file-write*)(allow file-write-data (literal \"/dev/null\")(literal \"/dev/tty\"))"
	for _, path := range []string{codexHome, temp} {
		if path == "" {
			continue
		}
		if canonical, err := filepath.EvalSymlinks(path); err == nil {
			path = canonical
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) == "/" {
			return "", fmt.Errorf("invalid Codex writable directory %q", path)
		}
		profile += darwinFileRule("allow file-write*", path)
	}
	// Apply the project denial after the runtime directories, which may
	// contain the checkout (for example a checkout under TMPDIR).
	if readOnly {
		profile += darwinFileRule("deny file-write*", root)
	} else {
		profile += darwinFileRule("allow file-write*", root)
		for _, name := range []string{".git", ".codex", ".agents"} {
			profile += darwinFileRule("deny file-write*", filepath.Join(root, name))
		}
	}
	if planner {
		for _, name := range []string{"marshal", "proposals"} {
			path := statepath.Path(root, name)
			if err := statepath.CheckPath(root, path); err != nil {
				return "", err
			}
			profile += darwinFileRule("allow file-write*", path)
			profile += "(deny file-write-unlink (literal " + strconv.Quote(path) + "))"
		}
		for _, path := range []string{"state.db", "state.db-wal", "state.db-shm", "state.db-journal", "knowledge", "backups", "architecture"} {
			profile += darwinFileRule("deny file-read* file-write*", statepath.Path(root, path))
		}
	}
	for path := root; ; path = filepath.Dir(path) {
		profile += "(deny file-write-unlink (literal " + strconv.Quote(path) + "))"
		if path == filepath.Dir(path) {
			break
		}
	}
	return profile, nil
}

func darwinFileRule(operation, path string) string {
	return "(" + operation + " (subpath " + strconv.Quote(path) + "))"
}
