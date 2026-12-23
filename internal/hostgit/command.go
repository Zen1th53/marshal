// Package hostgit confines the runtime's host Git invocations to built-in operations.
package hostgit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Command disables repository-selected programs, preserving the configured identity.
func Command(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	return command(ctx, dir, false, args...)
}

// ListFilesCommand lists tracked and untracked files using Git's standard
// ignores, including the user's configured excludes file.
func ListFilesCommand(ctx context.Context, dir string, excludes ...string) (*exec.Cmd, error) {
	args := []string{"-c", "core.untrackedCache=false", "ls-files", "-z", "--cached", "--others", "--exclude-standard"}
	for _, pattern := range excludes {
		args = append(args, "--exclude="+pattern)
	}
	return command(ctx, dir, true, args...)
}

// IgnoredCommand ends with 0 when Git's standard ignores leave the path out and
// with 1 when they do not. The letter case of a name makes no difference.
func IgnoredCommand(ctx context.Context, dir, path string) (*exec.Cmd, error) {
	return command(ctx, dir, true, "-c", "core.ignorecase=true", "check-ignore", "-q", "--", "./"+path)
}

func command(ctx context.Context, dir string, standardExcludes bool, args ...string) (*exec.Cmd, error) {
	worktree, gitdir, pinned, err := pinnedPaths(dir)
	if !pinned && err == nil {
		worktree, gitdir, err = repositoryPaths(dir, false)
	}
	if err != nil {
		return nil, err
	}
	binary := gitBinary()
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "GIT_CONFIG_GLOBAL" || key == "GIT_CONFIG_SYSTEM" || !strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "GIT_AUTHOR_") || strings.HasPrefix(key, "GIT_COMMITTER_") {
			env = append(env, entry)
		}
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ATTR_NOSYSTEM=1", "GIT_PAGER=cat", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1")
	// A read must not lock the index to save what it learned: one that is
	// cancelled in that moment leaves index.lock behind.
	env = append(env, "GIT_OPTIONAL_LOCKS=0")
	if standardExcludes {
		env = append(env, "LC_ALL=C")
	}
	flags := []string{"--work-tree=" + worktree, "--git-dir=" + gitdir, "-c", "core.worktree=" + worktree, "-c", "core.bare=false", "-c", "core.sparseCheckout=false", "-c", "core.sparseCheckoutCone=false", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.alternateRefsCommand=", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.pager=cat", "-c", "diff.external=", "-c", "log.diffMerges=separate", "-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false", "-c", "core.attributesFile=/dev/null", "-c", "submodule.recurse=false", "-c", "diff.ignoreSubmodules=all", "-C", worktree}
	if !standardExcludes {
		flags = append(flags, "-c", "core.excludesFile=/dev/null")
	}
	if len(args) > 0 && args[0] == "merge" {
		for _, arg := range args[1:] {
			if arg == "--" {
				break
			}
			if arg == "--verify-signatures" || strings.HasPrefix(arg, "--verify-signatures=") {
				return nil, fmt.Errorf("host merge cannot enforce required signature verification without external programs")
			}
		}
	}
	if len(args) > 0 && args[0] == "merge" && (len(args) == 1 || args[1] != "--abort") {
		policy := exec.CommandContext(ctx, binary, append(append([]string(nil), flags...), "config", "--bool", "--get-all", "merge.verifySignatures")...)
		policy.Env = env
		output, err := policy.Output()
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
			return nil, fmt.Errorf("inspect Git signature policy: %w", err)
		}
		for _, value := range strings.Fields(string(output)) {
			if value == "true" {
				return nil, fmt.Errorf("host merge cannot enforce required signature verification without external programs")
			}
		}
	}
	// Also prevent helpers if configuration changes after inspection. Git still
	// enforces its signature policy, but cannot launch a repository-selected program.
	for _, key := range []string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program"} {
		flags = append(flags, "-c", key+"=/usr/bin/false")
	}
	var output []byte
	if !standardExcludes && !runsNoHelper(args) {
		if output, err = helperConfig(ctx, binary, flags, env); err != nil {
			return nil, err
		}
	}
	for _, key := range strings.Split(string(output), "\x00") {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "filter.") {
			value := ""
			switch {
			case strings.HasSuffix(lower, ".clean"), strings.HasSuffix(lower, ".smudge"), strings.HasSuffix(lower, ".process"):
			case strings.HasSuffix(lower, ".required"):
				value = "false"
			default:
				continue
			}
			if strings.ContainsRune(key, '=') {
				return nil, fmt.Errorf("cannot disable Git filter with an ambiguous configuration key")
			}
			flags = append(flags, "-c", key+"="+value)
		}
		if strings.HasPrefix(lower, "merge.") && strings.HasSuffix(lower, ".driver") && len(args) > 0 &&
			(args[0] == "cherry-pick" || args[0] == "merge" && (len(args) == 1 || args[1] != "--abort")) {
			return nil, fmt.Errorf("host merge requires built-in merge drivers")
		}
	}
	if len(args) > 0 && (args[0] == "diff" || args[0] == "show" || args[0] == "log") {
		safe := []string{"--no-ext-diff", "--no-textconv"}
		if args[0] != "diff" {
			safe = append(safe, "--no-show-signature")
		}
		end := len(args)
		for i, arg := range args {
			if arg == "--" {
				end = i
				break
			}
			if arg == "--remerge-diff" || arg == "--diff-merges=remerge" || arg == "--diff-merges=r" || (arg == "--diff-merges" && i+1 < len(args) && (args[i+1] == "remerge" || args[i+1] == "r")) {
				return nil, fmt.Errorf("host inspection requires built-in merge drivers")
			}
		}
		args = append(append(append([]string(nil), args[:end]...), safe...), args[end:]...)
	}
	if len(args) > 0 && args[0] == "cherry-pick" {
		flags = append(flags, "-c", "rerere.enabled=false")
	}
	cmd := exec.CommandContext(ctx, binary, append(flags, args...)...)
	cmd.Env = env
	// A cancelled Git ends by itself first: it then removes its lock files. A
	// killed one leaves index.lock behind, which blocks the worktree for good.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	return cmd, nil
}

// runsNoHelper reports a command that reads only commits, references, paths and
// the kind of an object.
// It never passes file contents through a filter, a diff or a merge driver, so
// there is no helper to look for before it. The file listing of
// ListFilesCommand is the same. Every other command is inspected first.
func runsNoHelper(args []string) bool {
	switch {
	case len(args) == 0:
		return false
	case args[0] == "rev-parse", args[0] == "merge-base":
		return true
	case len(args) == 3 && args[0] == "cat-file":
		return args[1] == "-t"
	case len(args) > 1 && args[0] == "ls-files" && args[1] == "--cached":
		return !slices.ContainsFunc(args[2:], func(arg string) bool {
			return arg != "-z" && arg != "--ignored" && arg != "--exclude-standard"
		})
	}
	return false
}

// helperConfig names the filter, diff and merge settings of the repository.
func helperConfig(ctx context.Context, binary string, flags, env []string) ([]byte, error) {
	config := exec.CommandContext(ctx, binary, append(append([]string(nil), flags...), "config", "--null", "--name-only", "--get-regexp", "^(filter|diff|merge)\\.")...)
	config.Env = env
	config.WaitDelay = time.Second
	output, err := config.Output()
	if errors.Is(err, exec.ErrWaitDelay) && config.ProcessState.Success() {
		err = nil
	}
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return nil, fmt.Errorf("inspect Git helper configuration: %w", err)
	}
	return output, nil
}

// Discover metadata from the filesystem, never from repository configuration.
// Linked worktrees use a gitdir file; explicit command-line paths then take
// precedence over both config and config.worktree settings.
func repositoryPaths(dir string, discover bool) (string, string, error) {
	if dir == "" {
		dir = "."
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	root, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", "", err
	}
	for {
		metadata := filepath.Join(root, ".git")
		info, err := os.Lstat(metadata)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", "", fmt.Errorf("Git metadata entry .git is a symlink")
			}
			if info.Mode().IsRegular() {
				data, err := readRepositoryDescriptor(root, ".git")
				if err != nil {
					return "", "", err
				}
				pointer, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
				if !ok || pointer == "" {
					return "", "", fmt.Errorf("invalid Git metadata pointer")
				}
				metadata = pointer
				if !filepath.IsAbs(metadata) {
					metadata = filepath.Join(root, metadata)
				}
			}
			metadata, err = filepath.EvalSymlinks(metadata)
			if err != nil {
				return "", "", err
			}
			info, err = os.Stat(metadata)
			if err != nil || !info.IsDir() {
				return "", "", fmt.Errorf("Git metadata is not a directory")
			}
			return root, metadata, nil
		}
		if !os.IsNotExist(err) {
			return "", "", err
		}
		// A missing worker .git remains pinned here. Git may initialize it or
		// report a missing repository, but cannot search a parent repository.
		if !discover {
			return root, metadata, nil
		}
		parent := filepath.Dir(root)
		if parent == root {
			return "", "", fmt.Errorf("not a git repository: %s", dir)
		}
		root = parent
	}
}

func readRepositoryDescriptor(dir, name string) ([]byte, error) {
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxDescriptorBytes = 16 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxDescriptorBytes+1))
	if err == nil && len(data) > maxDescriptorBytes {
		return nil, fmt.Errorf("Git descriptor %s exceeds %d bytes", name, maxDescriptorBytes)
	}
	return data, err
}

// Fallback identity for commits MARSHAL records for its own bookkeeping on a
// machine where Git has no usable identity.
const (
	FallbackName  = "MARSHAL"
	FallbackEmail = "marshal@localhost"
)

// CommitCommand is Command for a commit MARSHAL itself records (project
// initialization). When Git can already resolve author and committer identities
// (configuration, environment or its own detection) nothing is added, so a
// configured identity is never overridden. Only when it cannot does the commit
// carry the neutral MARSHAL identity. args are the full Git arguments,
// starting at "commit".
func CommitCommand(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	for _, variable := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		probe, err := Command(ctx, dir, "var", variable)
		if err != nil {
			return nil, err
		}
		if err := probe.Run(); err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return nil, err
			}
			args = append([]string{"-c", "user.name=" + FallbackName, "-c", "user.email=" + FallbackEmail}, args...)
			break
		}
	}
	return Command(ctx, dir, args...)
}

// Root discovers a project from a subdirectory without consulting Git settings.
// Worker bookkeeping uses Command directly and never falls back to a parent.
func Root(dir string) (string, error) {
	root, _, err := repositoryPaths(dir, true)
	return root, err
}

// ObservationStamp is a cheap invalidation hint for display caches. It
// follows the same worktree resolution as Command and never invokes git.
// A commit or checkout usually updates logs/HEAD even when HEAD is symbolic.
func ObservationStamp(dir string) (stamp [5]int64) {
	root, metadata, err := repositoryPaths(dir, true)
	if err != nil {
		return
	}
	for i, path := range []string{root, filepath.Join(metadata, "index"), filepath.Join(metadata, "HEAD"), filepath.Join(metadata, "logs", "HEAD"), filepath.Join(metadata, "config")} {
		if info, err := os.Lstat(path); err == nil {
			stamp[i] = info.ModTime().UnixNano()
		}
	}
	return
}
