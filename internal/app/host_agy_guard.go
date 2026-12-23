package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// agy takes no permission rules for a conversation: `agy acp` has no --settings.
// It does run the hooks of the folder it works in, and a PreToolUse hook that
// says no stops the tool, also one that agy would have used without asking. So
// for as long as Marshal has a conversation with agy, the folder has a hooks file
// of Marshal's that asks Marshal before each tool.
//
// The hook reads what the tool was given. Unlike the operating system it does not
// see what a program opens by itself, so a command that hides the name of a file
// is held back only by agy's question to the owner.

const (
	agyHooksFile = ".agents/hooks.json"
	agyGuardName = "marshal-guard"

	// AgyGuardRoleVar tells the hook whose conversation it is. Without it the
	// stricter rules hold.
	AgyGuardRoleVar = "MARSHAL_AGY_GUARD"
	// AgyGuardToolsVar has the full names of Marshal's own tools, with commas.
	// Without it no tool is exempt.
	AgyGuardToolsVar = "MARSHAL_AGY_GUARD_TOOLS"

	agyGuardBroken = "Marshal could not check this tool call, so it does not run."
	agyGuardOwn    = "This file is Marshal's guard for this conversation."

	// The hook says nothing: agy goes on by its own rules. "allow" would take
	// the owner's question away.
	agyGuardNothing = "{}"
)

// agyRemoteCommands reach other machines. The owner is asked each time, also in
// a mode in which agy would not ask.
var agyRemoteCommands = []string{"ssh", "scp", "sftp", "rsync"}

// AgyGuardAnswer is what the hook answers agy about one tool call. root is the
// project, dir the folder with the hooks file, which for the work of a worker
// taken over is another one, role the value of AgyGuardRoleVar and ownTools that of
// AgyGuardToolsVar.
func AgyGuardAnswer(root, dir, role, ownTools string, payload []byte) string {
	answer := func(decision, reason string) string {
		out, _ := json.Marshal(map[string]string{"decision": decision, "reason": reason})
		return string(out)
	}
	var in struct {
		Cwd      string `json:"cwd"`
		ToolCall struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"toolCall"`
	}
	if json.Unmarshal(payload, &in) != nil || in.ToolCall.Name == "" || root == "" || dir == "" {
		return answer("deny", agyGuardBroken)
	}
	var args any
	if len(in.ToolCall.Args) > 0 && json.Unmarshal(in.ToolCall.Args, &args) != nil {
		return answer("deny", agyGuardBroken)
	}
	tool := strings.ToLower(in.ToolCall.Name)
	ask := readHostAsk(chattransport.PermissionAsk{ToolName: in.ToolCall.Name, Input: in.ToolCall.Args})
	for _, command := range ask.commands {
		if marshal.RunsAsRoot(command, func(program string) bool { return MarshalWrapperCommands[program] }) {
			return answer("deny", marshal.RootCommandRefusal)
		}
	}
	if slices.Contains(strings.Split(ownTools, ","), in.ToolCall.Name) {
		// Marshal's own tools name its folders. The host answers for them.
		return agyGuardNothing
	}
	if namesOperatorFolder(ask, in.ToolCall.Args) {
		return answer("deny", marshal.OperatorFolderRefusal)
	}
	at := agyGuardPlace{root: root, guard: dir, dirs: []string{in.Cwd, dir}, search: strings.Contains(tool, "grep")}
	if in.Cwd == "" {
		at.dirs[0] = dir
	}
	named := at.names(args, ask.commands)
	if slices.ContainsFunc(named, at.isGuard) || len(ask.commands) > 0 && slices.ContainsFunc(named, at.isGuardFolder) {
		return answer("deny", agyGuardOwn)
	}
	if role != string(HostRoleSession) {
		rules := hostRules{root: root, dir: at.dirs[0]}
		if rules.touchesPrivateState(ask) || slices.ContainsFunc(named, at.isPrivate) {
			return answer("deny", privateStateRefusal)
		}
	}
	for _, command := range ask.commands {
		for _, word := range shellWords(command) {
			if slices.Contains(agyRemoteCommands, strings.ToLower(filepath.Base(word))) {
				return answer("force_ask", "This command reaches another machine.")
			}
		}
	}
	return agyGuardNothing
}

// agyGuardPlace finds the files that a tool call names.
type agyGuardPlace struct {
	root   string
	guard  string   // the folder with Marshal's hooks file
	dirs   []string // where a relative name may start
	search bool     // the tool reads everything below a folder
}

func shellWords(command string) []string {
	return strings.FieldsFunc(command, func(c rune) bool { return strings.ContainsRune(" \t\r\n;|&(){}<>`\"'=", c) })
}

// names are the full paths of every word of the commands, and of every other
// value that can be a path as a whole. The text of a file is not one.
func (p *agyGuardPlace) names(args any, commands []string) []string {
	var values []string
	var walk func(key string, value any)
	walk = func(key string, value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, inner := range value {
				walk(strings.ToLower(key), inner)
			}
		case []any:
			for _, inner := range value {
				walk(key, inner)
			}
		case string:
			value = strings.TrimPrefix(strings.TrimSpace(value), "file://")
			if value == "" || strings.ContainsAny(value, "\n\x00") {
				return
			}
			if key == "cwd" {
				if !filepath.IsAbs(value) {
					value = filepath.Join(p.dirs[0], value)
				}
				p.dirs = append(p.dirs, value)
			}
			if filepath.IsAbs(value) || !strings.ContainsAny(value, " \t") {
				values = append(values, value)
			}
		}
	}
	walk("", args)
	for _, command := range commands {
		if strings.Contains(strings.ToLower(command), statepath.DirName) {
			// It may go into the folder first and name the file there.
			p.dirs = append(p.dirs, statepath.Path(p.root))
		}
		values = append(values, shellWords(command)...)
	}
	var paths []string
	for _, value := range values {
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(value, "~/") {
			value = filepath.Join(home, value[2:])
		}
		if filepath.IsAbs(value) {
			paths = append(paths, filepath.Clean(value))
			continue
		}
		for _, dir := range p.dirs {
			paths = append(paths, filepath.Join(dir, value))
		}
	}
	return paths
}

// is reports that a path, or the file its links lead to, is the one of a folder
// at rel, or below it when below is set. Case does not count: on some systems it
// makes no difference to the file. A path with a pattern is every file that fits.
func (p *agyGuardPlace) is(path, folder, rel string, below bool) bool {
	forms := []string{path, resolvedPath(path)}
	for _, root := range []string{folder, resolvedPath(folder)} {
		want := strings.ToLower(filepath.Join(root, filepath.FromSlash(rel)))
		for _, form := range forms {
			form = strings.ToLower(form)
			if form == want || below && strings.HasPrefix(form, want+string(filepath.Separator)) {
				return true
			}
			if fits, err := filepath.Match(form, want); err == nil && fits {
				return true
			}
		}
	}
	return false
}

func (p *agyGuardPlace) isGuard(path string) bool { return p.is(path, p.guard, agyHooksFile, false) }

// isGuardFolder: a command that moves, removes or enters the folder reaches the
// file without its name. A bare * is no such name, a shell leaves .agents out.
func (p *agyGuardPlace) isGuardFolder(path string) bool {
	return !strings.HasPrefix(filepath.Base(path), "*") && p.is(path, p.guard, filepath.Dir(agyHooksFile), false)
}

func (p *agyGuardPlace) isPrivate(path string) bool {
	if p.search && p.is(path, p.root, statepath.DirName, false) {
		return true
	}
	return slices.ContainsFunc(MarshalPrivateStatePaths(), func(rel string) bool {
		return p.is(path, p.root, statepath.DirName+"/"+strings.TrimSuffix(rel, "/"), strings.HasSuffix(rel, "/"))
	})
}

// resolvedPath follows the links of the part of a path that exists.
func resolvedPath(path string) string {
	rest := ""
	for at := path; ; at = filepath.Dir(at) {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(real, rest)
		}
		if at == filepath.Dir(at) {
			return path
		}
		rest = filepath.Join(filepath.Base(at), rest)
	}
}

var agyGuardMu sync.Mutex

// agyGuards counts the conversations that need the hooks file of a folder.
var agyGuards = map[string]int{}

// errOwnAgyHooks: the owner has a hooks file there, which Marshal never changes.
var errOwnAgyHooks = errors.New("this project has its own " + agyHooksFile)

func agyGuardCommand(root, dir string) string {
	binary := os.Getenv("MARSHAL_MCP_BINARY")
	if binary == "" {
		binary, _ = os.Executable()
	}
	if binary == "" {
		binary = "marshal"
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	broken, _ := json.Marshal(map[string]string{"decision": "deny", "reason": agyGuardBroken})
	// A hook that fails counts as none, so the shell answers when Marshal cannot.
	return fmt.Sprintf("%s mcp agy-guard --project %s --dir %s --owner-pid %d || echo %s", quote(binary), quote(root), quote(dir), os.Getpid(), quote(string(broken)))
}

var agyGuardOwner = regexp.MustCompile(` mcp agy-guard --project .* --owner-pid (\d+) \|\| echo `)

// readAgyGuard reads a hooks file that is Marshal's and nothing else.
func readAgyGuard(path string) (pid int, ok bool) {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return 0, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var file map[string]map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &file) != nil || len(file) != 1 || len(file[agyGuardName]) != 1 {
		return 0, false
	}
	groups := file[agyGuardName]["PreToolUse"]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		return 0, false
	}
	owner := agyGuardOwner.FindStringSubmatch(groups[0].Hooks[0].Command)
	if owner == nil {
		return 0, false
	}
	pid, err = strconv.Atoi(owner[1])
	return pid, err == nil
}

// IsAgyGuardFile reports the hooks file that Marshal writes for agy, which is no
// change to the project.
func IsAgyGuardFile(path string) bool {
	if !strings.HasSuffix(filepath.ToSlash(path), "/"+agyHooksFile) {
		return false
	}
	_, ok := readAgyGuard(path)
	return ok
}

// agyGuardFits reports whether Marshal's hooks file can be in a folder.
func agyGuardFits(dir string) error {
	path := filepath.Join(dir, filepath.FromSlash(agyHooksFile))
	if info, err := os.Lstat(filepath.Dir(path)); err == nil && !info.IsDir() {
		return errOwnAgyHooks
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, ours := readAgyGuard(path); !ours {
		return errOwnAgyHooks
	}
	return nil
}

// holdAgyGuard writes the hooks file for one conversation that works in dir. The
// last one to release it removes it.
func holdAgyGuard(ctx context.Context, dir, root string) (release func(), err error) {
	agyGuardMu.Lock()
	defer agyGuardMu.Unlock()
	if err := agyGuardFits(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, filepath.FromSlash(agyHooksFile))
	pid, exists := readAgyGuard(path)
	if exists && pid == os.Getpid() && agyGuards[path] > 0 {
		agyGuards[path]++ // it already serves another conversation
		return releaseAgyGuard(path), nil
	}
	data, err := json.MarshalIndent(map[string]any{agyGuardName: map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "*", "hooks": []any{map[string]any{"type": "command", "command": agyGuardCommand(root, dir), "timeout": 10}}}}}}, "", "  ")
	if err != nil {
		return nil, err
	}
	keepAgyGuardOutOfGit(ctx, dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if exists {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	// Never over a file that came there meanwhile.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.Write(append(data, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	agyGuards[path]++
	return releaseAgyGuard(path), nil
}

func releaseAgyGuard(path string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			agyGuardMu.Lock()
			defer agyGuardMu.Unlock()
			if agyGuards[path]--; agyGuards[path] > 0 {
				return
			}
			delete(agyGuards, path)
			if pid, ok := readAgyGuard(path); ok && pid == os.Getpid() {
				removeAgyGuard(path)
			}
		})
	}
}

// removeAgyGuard also removes the folder, if nothing else is in it.
func removeAgyGuard(path string) {
	if os.Remove(path) == nil {
		_ = os.Remove(filepath.Dir(path))
	}
}

// SweepAgyGuard removes a hooks file whose Marshal is gone, as after a crash.
func SweepAgyGuard(dir string) {
	agyGuardMu.Lock()
	defer agyGuardMu.Unlock()
	path := filepath.Join(dir, filepath.FromSlash(agyHooksFile))
	pid, ok := readAgyGuard(path)
	if !ok || agyGuards[path] > 0 {
		return
	}
	if err := syscall.Kill(pid, 0); pid <= 0 || errors.Is(err, syscall.ESRCH) {
		removeAgyGuard(path)
	}
}

// SweepAgyGuards does the same for the project and for the folder of every
// worker: a conversation of the owner's can have run there.
func (r *Runtime) SweepAgyGuards() {
	SweepAgyGuard(r.layout.Root)
	workers, _ := os.ReadDir(r.layout.Worktrees)
	for _, folder := range workers {
		if folder.IsDir() {
			SweepAgyGuard(filepath.Join(r.layout.Worktrees, folder.Name()))
		}
	}
}

// keepAgyGuardOutOfGit adds the hooks file to the repository's own list of
// ignored files, which is not part of the project.
func keepAgyGuardOutOfGit(ctx context.Context, dir string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := gitMarshal(ctx, dir, "check-ignore", "-q", "--", agyHooksFile); err == nil {
		return
	}
	common, err := gitCommonDir(ctx, dir)
	if err != nil {
		return // no repository, nothing to commit to
	}
	prefix, err := gitMarshal(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return
	}
	// The folder's name is not a pattern.
	line := "/" + regexp.MustCompile(`[\\*?\[\]]`).ReplaceAllString(strings.TrimSpace(prefix), `\$0`) + agyHooksFile
	exclude := filepath.Join(common, "info", "exclude")
	data, _ := os.ReadFile(exclude)
	if slices.Contains(strings.Split(string(data), "\n"), line) || os.MkdirAll(filepath.Dir(exclude), 0o755) != nil {
		return
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}
	_, _ = f.WriteString(line + "\n")
}
