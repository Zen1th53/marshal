package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

type Bwrap struct {
	binary string
}

func NewBwrap(binary string) *Bwrap {
	return &Bwrap{binary: binary}
}

func (b *Bwrap) Probe(ctx context.Context) model.IsolationCapability {
	if runtime.GOOS != "linux" {
		return model.IsolationCapability{Level: model.IsolationProcessOnly, Reason: "bubblewrap is supported only on Linux"}
	}
	if b.binary == "" {
		return model.IsolationCapability{Level: model.IsolationProcessOnly, Reason: "bubblewrap path is empty"}
	}
	if _, err := os.Stat(b.binary); err != nil {
		return model.IsolationCapability{Level: model.IsolationProcessOnly, Reason: "bubblewrap binary is unavailable"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	args := append(namespaceArgs(), "--unshare-net")
	for _, path := range systemPaths() {
		args = append(args, "--ro-bind", path, path)
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--", "/usr/bin/true")
	cmd := exec.CommandContext(probeCtx, b.binary, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return model.IsolationCapability{
			Level:  model.IsolationProcessOnly,
			Reason: fmt.Sprintf("bubblewrap namespace probe failed: %v: %s", err, bounded(output, 256)),
		}
	}
	return model.IsolationCapability{
		Level: model.IsolationBwrap, Available: true, Filesystem: true, Process: true,
		Network: true, Reason: "bubblewrap namespace probe passed",
	}
}

func (b *Bwrap) Wrap(request model.SandboxRequest, command []string) (model.CommandSpec, error) {
	if len(command) == 0 {
		return model.CommandSpec{}, fmt.Errorf("%w: sandbox command is empty", model.ErrInvalid)
	}
	worktree, err := existingDirectory(request.Worktree)
	if err != nil {
		return model.CommandSpec{}, fmt.Errorf("%w: worktree: %v", model.ErrInvalid, err)
	}
	if !request.WorkerMCPMask.ValidEnvelope(request) {
		return model.CommandSpec{}, fmt.Errorf("%w: invalid sealed MCP mount envelope", model.ErrInvalid)
	}
	args := namespaceArgs()
	args = append(args, "--unshare-net")
	if request.Supervised {
		// A nested PID namespace hides the unfiltered bridge and bootstrap shell.
		command = append([]string{"/run/marshal-nested-bwrap", "--die-with-parent", "--unshare-pid", "--bind", "/", "/", "--dev-bind", "/dev", "/dev", "--proc", "/proc", "--"}, command...)
	}
	for _, path := range systemPaths() {
		args = append(args, "--ro-bind", path, path)
	}
	args = append(args,
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
		"--dir", "/home",
		"--dir", "/home/marshal",
		"--setenv", "HOME", "/home/marshal",
		"--setenv", "PATH", "/usr/bin:/bin",
	)
	// The sealed AGY global configuration must retain every mutable ancestor
	// at a mount boundary. Install these before the existing trap/scratch HOME
	// bind so synthetic canaries and normal HOME writes remain available.
	if !request.WorkerMCPMask.Empty() {
		args = append(args, "--tmpfs", "/home", "--dir", "/home/marshal")
		if request.ScratchHome == "" {
			args = append(args, "--tmpfs", "/home/marshal")
		}
	}
	// Outside folders go first so the worktree, scratch HOME and every later
	// mount still sit on top of them where paths nest.
	outsideArgs, err := outsideReadArgs(request.OutsideReads, worktree)
	if err != nil {
		return model.CommandSpec{}, err
	}
	args = append(args, outsideArgs...)
	bindMode := "--bind"
	if request.ReadOnlyWorktree {
		bindMode = "--ro-bind"
	}
	args = append(args, bindMode, worktree, worktree)
	hidden, err := hiddenDirArgs(request, worktree)
	if err != nil {
		return model.CommandSpec{}, err
	}
	args = append(args, hidden...)
	if request.ScratchHome != "" {
		home, err := existingDirectory(request.ScratchHome)
		if err != nil || home == worktree || pathWithin(worktree, home) || pathWithin(home, worktree) {
			return model.CommandSpec{}, fmt.Errorf("%w: scratch HOME must be outside the worktree", model.ErrInvalid)
		}
		args = append(args, "--bind", home, "/home/marshal")
	}
	for _, path := range request.WritableDirs {
		resolved, err := existingDirectory(path)
		if err != nil {
			return model.CommandSpec{}, fmt.Errorf("%w: writable bind %s: %v", model.ErrInvalid, path, err)
		}
		if request.ReadOnlyWorktree && (resolved == worktree || pathWithin(worktree, resolved) || pathWithin(resolved, worktree)) {
			return model.CommandSpec{}, fmt.Errorf("%w: writable bind overlaps tested source", model.ErrInvalid)
		}
		args = append(args, "--bind", resolved, resolved)
	}
	for _, mountPath := range request.WritableTmpfs {
		if !filepath.IsAbs(mountPath) {
			return model.CommandSpec{}, fmt.Errorf("%w: writable tmpfs path must be absolute: %s", model.ErrInvalid, mountPath)
		}
		if request.ReadOnlyWorktree && (mountPath == worktree || pathWithin(worktree, mountPath) || pathWithin(mountPath, worktree)) {
			return model.CommandSpec{}, fmt.Errorf("%w: writable tmpfs overlaps tested source", model.ErrInvalid)
		}
		args = append(args, "--tmpfs", mountPath)
	}
	for _, bind := range request.ReadOnlyBinds {
		if (isForbiddenCredentialPath(bind.Source) || isForbiddenCredentialPath(bind.Target)) && !request.WorkerMCPMask.Allows(bind.Source, bind.Target, worktree) {
			return model.CommandSpec{}, fmt.Errorf("%w: read-only bind to credential file forbidden: %s -> %s", model.ErrInvalid, bind.Source, bind.Target)
		}
		source, err := existingPath(bind.Source)
		if err != nil || !filepath.IsAbs(bind.Target) ||
			(!pathWithin("/home/marshal", bind.Target) && source != bind.Target && !request.WorkerMCPMask.Allows(source, bind.Target, worktree)) {
			return model.CommandSpec{}, fmt.Errorf("%w: invalid read-only bind %s -> %s", model.ErrInvalid, bind.Source, bind.Target)
		}
		if isForbiddenCredentialPath(source) && !request.WorkerMCPMask.Allows(source, bind.Target, worktree) {
			return model.CommandSpec{}, fmt.Errorf("%w: read-only bind to credential file forbidden: %s -> %s", model.ErrInvalid, source, bind.Target)
		}
		info, err := os.Stat(source)
		if err != nil {
			return model.CommandSpec{}, fmt.Errorf("%w: inspect read-only bind %s: %v", model.ErrInvalid, bind.Source, err)
		}
		if info.IsDir() && (isProviderStateDirectory(source) || isProviderStateDirectory(bind.Target)) && !request.WorkerMCPMask.Allows(source, bind.Target, worktree) {
			return model.CommandSpec{}, fmt.Errorf("%w: provider state directory bind forbidden: %s -> %s", model.ErrInvalid, bind.Source, bind.Target)
		}
		targetParent := filepath.Dir(bind.Target)
		if info.IsDir() {
			targetParent = bind.Target
		}
		args = append(args, "--dir", targetParent)
		args = append(args, "--ro-bind", source, bind.Target)
	}
	sizeBounded := true
	if !request.WorkerMCPMask.Empty() {
		sizeBounded = bwrapSupportsOption(b.binary, "--size")
	}
	projectMounts, projectEvidence, err := workerProjectCacheMounts(request, sizeBounded)
	if err != nil {
		return model.CommandSpec{}, err
	}
	args = append(args, projectMounts...)
	isolationReason := "bubblewrap command envelope"
	if len(request.OutsideReads) > 0 {
		folders := make([]string, 0, len(request.OutsideReads))
		for _, read := range request.OutsideReads {
			folders = append(folders, read.Folder)
		}
		isolationReason += "; outside folders read-only: " + strings.Join(folders, ", ")
	}
	if projectEvidence != "" {
		isolationReason += "; " + projectEvidence
	}
	var socketMounts []string
	if !request.Supervised {
		var guarded []string
		socketMounts, guarded, err = workerlaunch.SandboxSocketBoundary(command)
		if err != nil {
			return model.CommandSpec{}, err
		}
		command = guarded
		if request.NetworkAllowed {
			// Keep the unfiltered egress bridge outside the worker's proc namespace.
			command = append([]string{"/run/marshal-nested-bwrap", "--die-with-parent", "--unshare-pid", "--bind", "/", "/", "--dev-bind", "/dev", "/dev", "--proc", "/proc", "--"}, command...)
			socketMounts = append(socketMounts, "--ro-bind", b.binary, "/run/marshal-nested-bwrap")
		}
	}
	if request.NetworkAllowed {
		isolationReason += "; isolated network with per-run Unix egress proxy"
		bridgeArgs, argv, err := egressEnvelope(request.EgressSocket, request.BridgeBinary, command)
		if err != nil {
			return model.CommandSpec{}, fmt.Errorf("%w: egress bridge: %v", model.ErrUnavailable, err)
		}
		args = append(args, bridgeArgs...)
		command = argv
		request.ExtraEnv = append(append([]string(nil), request.ExtraEnv...), proxyEnvironment()...)
	}
	if request.Supervised {
		// Apply reserved executable/observer mounts after caller-supplied mounts.
		args = append(args, "--ro-bind", b.binary, "/run/marshal-nested-bwrap", "--ro-bind", request.SupervisorBinary, supervisorPath, "--ro-bind", request.SupervisorSocket, "/run/marshal-observer.sock")
	}

	args = append(args, socketMounts...)
	extraEnv := workerenv.ChildEnv(request.ExtraEnv)
	for _, key := range extraEnv.Unset {
		args = append(args, "--unsetenv", key)
	}
	for _, entry := range extraEnv.Set {
		key, value, _ := strings.Cut(entry, "=")
		args = append(args, "--setenv", key, value)
	}
	args = append(args, "--chdir", worktree, "--")
	args = append(args, command...)
	baseEnv := workerenv.ChildEnv(append([]string{"HOME=/home/marshal", "PATH=/usr/bin:/bin"}, request.ExtraEnv...))
	return model.CommandSpec{
		Path: b.binary,
		Args: args,
		Env:  baseEnv.Set,
		Dir:  worktree,
		Isolation: model.IsolationCapability{
			Level: model.IsolationBwrap, Available: true, Filesystem: true, Process: true,
			Network: request.NetworkAllowed, Reason: isolationReason,
		},
	}, nil
}

// hiddenDirArgs covers the hidden folder of the worktree with an empty one, so
// that files which appear in it later stay hidden too, and puts the shown
// folders back read-only.
func hiddenDirArgs(request model.SandboxRequest, worktree string) ([]string, error) {
	if request.HiddenDir == "" {
		if len(request.ShownDirs) > 0 {
			return nil, fmt.Errorf("%w: shown folders without a hidden one", model.ErrInvalid)
		}
		return nil, nil
	}
	hidden := filepath.Join(worktree, request.HiddenDir)
	if info, err := os.Lstat(hidden); err != nil || !info.IsDir() || !pathWithin(worktree, hidden) {
		return nil, fmt.Errorf("%w: hidden folder %s is not a folder of the worktree", model.ErrInvalid, request.HiddenDir)
	}
	args := []string{"--tmpfs", hidden}
	for _, name := range request.ShownDirs {
		shown := filepath.Join(hidden, name)
		if !pathWithin(hidden, shown) {
			return nil, fmt.Errorf("%w: shown folder %s is not in the hidden one", model.ErrInvalid, name)
		}
		// A link could lead to what is hidden.
		if info, err := os.Lstat(shown); err == nil && info.IsDir() {
			args = append(args, "--ro-bind", shown, shown)
		}
	}
	return append(args, "--remount-ro", hidden), nil
}

// outsideReadArgs mounts each requested outside folder read-only at its own
// path and hides its masked credential stores and sockets. A folder must be a
// resolved absolute directory that neither contains nor lies inside the
// worktree, and is never a credential or provider state directory itself.
func outsideReadArgs(reads []model.OutsideRead, worktree string) ([]string, error) {
	var args []string
	for _, read := range reads {
		folder, err := existingDirectory(read.Folder)
		if err != nil || folder != filepath.Clean(read.Folder) || folder == "/" {
			return nil, fmt.Errorf("%w: invalid outside read folder %s", model.ErrInvalid, read.Folder)
		}
		if folder == worktree || pathWithin(worktree, folder) || pathWithin(folder, worktree) ||
			folder == "/home/marshal" || pathWithin("/home/marshal", folder) {
			return nil, fmt.Errorf("%w: outside read folder overlaps the sandbox: %s", model.ErrInvalid, folder)
		}
		if isForbiddenCredentialPath(folder) || isProviderStateDirectory(folder) {
			return nil, fmt.Errorf("%w: outside read folder is a credential store: %s", model.ErrInvalid, folder)
		}
		args = append(args, "--ro-bind", folder, folder)
		for _, dir := range read.MaskDirs {
			if !pathWithin(folder, dir) {
				return nil, fmt.Errorf("%w: outside read mask %s is not inside %s", model.ErrInvalid, dir, folder)
			}
			args = append(args, "--tmpfs", dir)
		}
		for _, file := range read.MaskFiles {
			if !pathWithin(folder, file) {
				return nil, fmt.Errorf("%w: outside read mask %s is not inside %s", model.ErrInvalid, file, folder)
			}
			args = append(args, "--ro-bind", "/dev/null", file)
		}
	}
	return args, nil
}

func pathWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && relative != "." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func ChooseIsolation(capability model.IsolationCapability, risk model.Risk, networkAllowed bool) (model.IsolationCapability, error) {
	if capability.Available && capability.Level == model.IsolationBwrap {
		capability.Network = networkAllowed
		return capability, nil
	}
	// Process-only execution cannot enforce filesystem or network policy, so
	// no risk class may fall back to it.
	_ = risk
	blocked := model.IsolationCapability{
		Level: model.IsolationBlocked, Available: false, Network: networkAllowed,
		Reason: "required isolation cannot be enforced (bubblewrap unavailable; process-only execution is never permitted because it cannot enforce filesystem or network policy)",
	}
	return blocked, fmt.Errorf("%w: %s", model.ErrUnavailable, blocked.Reason)
}

func namespaceArgs() []string {
	return []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-user",
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
	}
}

func systemPaths() []string {
	candidates := []string{"/usr", "/bin", "/lib", "/lib64", "/etc"}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			paths = append(paths, candidate)
		}
	}
	return paths
}

func existingDirectory(path string) (string, error) {
	resolved, err := existingPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory")
	}
	return resolved, nil
}

func existingPath(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func bounded(value []byte, limit int) string {
	if len(value) > limit {
		value = value[:limit]
	}
	return string(value)
}

var forbiddenCredentialPatterns = []string{
	".marshal-operator",
	".ssh", ".aws", ".netrc", ".gnupg", ".kube", "id_rsa", "id_ed25519",
	".docker/config.json", ".vault-token", ".git-credentials", "auth.json",
	"config.toml", "config.json", "claude.md", "agents.md",
	"/home/marshal/.config/",
}

func isForbiddenCredentialPath(path string) bool {
	lower := strings.ToLower(filepath.ToSlash(path))
	for _, pattern := range forbiddenCredentialPatterns {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

func isProviderStateDirectory(path string) bool {
	lower := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	base := filepath.Base(lower)
	if base == "config" && filepath.Base(filepath.Dir(lower)) == ".gemini" {
		return true
	}
	if base == ".codex" || base == ".claude" || base == ".opencode" || base == ".gemini" {
		return true
	}
	for _, provider := range []string{"codex", "claude", "opencode", "gemini", "antigravity"} {
		if strings.Contains(lower, "/.config/"+provider) {
			return true
		}
	}
	return false
}
