package execution

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/statepath"
)

const (
	workspaceLargeFile = 8 << 20
	workspaceScanTime  = 10 * time.Second
)

type workspaceLimits struct {
	entries int
	bytes   int64
}

var defaultWorkspaceLimits = workspaceLimits{entries: 50_000, bytes: 512 << 20}

type WorkspaceScanLimit struct {
	reason string
}

func (e *WorkspaceScanLimit) Error() string {
	return "This folder is too large to scan. " + e.reason + "."
}

type workspaceFiles struct {
	ctx          context.Context
	root         *os.Root
	limits       workspaceLimits
	entries      int
	bytes        int64
	includeLarge bool
	files        map[string]os.FileInfo
	buffer       []byte
}

// CheckWorkspaceSize uses metadata only. Before Git setup, the content budget
// includes large files because the initial commit would have to read them.
func CheckWorkspaceSize(ctx context.Context, dir string, git bool) error {
	return withWorkspaceFiles(ctx, dir, git, defaultWorkspaceLimits, nil)
}

func withWorkspaceFiles(ctx context.Context, dir string, git bool, limits workspaceLimits, use func(*workspaceFiles) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	budgetCtx, cancel := context.WithTimeout(ctx, workspaceScanTime)
	defer cancel()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	scan := &workspaceFiles{ctx: budgetCtx, root: root, limits: limits, includeLarge: use == nil && !git}
	if use != nil {
		scan.files = make(map[string]os.FileInfo)
	}
	if git {
		err = scan.gitFiles(dir)
	} else {
		err = scan.walk(".")
	}
	if err == nil && use != nil {
		err = use(scan)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if budgetCtx.Err() != nil {
		return &WorkspaceScanLimit{reason: "The scan reached its 10-second time limit"}
	}
	return err
}

func (s *workspaceFiles) count() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.entries++
	if s.entries > s.limits.entries {
		return &WorkspaceScanLimit{reason: fmt.Sprintf("The scan found more than %d files and folders", s.limits.entries)}
	}
	return nil
}

func (s *workspaceFiles) add(path string, info os.FileInfo) error {
	if info.Mode().IsRegular() && (s.includeLarge || info.Size() <= workspaceLargeFile) {
		if err := s.consume(info.Size()); err != nil {
			return err
		}
	}
	if s.files != nil {
		s.files[path] = info
	}
	return nil
}

func (s *workspaceFiles) consume(size int64) error {
	if size > s.limits.bytes-s.bytes {
		return &WorkspaceScanLimit{reason: fmt.Sprintf("There are more than %d MiB of file contents to check", s.limits.bytes>>20)}
	}
	s.bytes += size
	return nil
}

func (s *workspaceFiles) gitFiles(dir string) error {
	cmd, err := hostgit.ListFilesCommand(s.ctx, dir, "/"+statepath.DirName, "/"+statepath.OtherDirName)
	if err != nil {
		return err
	}
	// Use one bounded NUL-delimited record at a time. Close the pipe before
	// waiting on an early return so Git cannot wait on a blocked write.
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = out.Close()
		return err
	}
	defer func() {
		_ = out.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	paths := bufio.NewScanner(out)
	paths.Buffer(make([]byte, 4096), 64<<10)
	paths.Split(splitWorkspacePath)
	parents := make(map[string]bool)
	seen := make(map[string]struct{})
	for paths.Scan() {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		path := filepath.FromSlash(strings.TrimSuffix(paths.Text(), "/"))
		if !filepath.IsLocal(path) || path == "." {
			return fmt.Errorf("invalid workspace path from Git: %q", path)
		}
		if _, ok := seen[path]; ok {
			continue
		}
		first, _, _ := strings.Cut(filepath.ToSlash(path), "/")
		if first == ".git" || statepath.Reserved(first) {
			continue
		}
		if err := s.count(); err != nil {
			return err
		}
		seen[path] = struct{}{}
		valid, err := s.gitParent(filepath.Dir(path), parents)
		if err != nil {
			return err
		}
		if !valid {
			continue
		}
		info, err := s.root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			// Git still lists deleted tracked files. Their absence affects the
			// digest exactly as it does for deleted untracked files.
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			if err := s.add(path, info); err != nil {
				return err
			}
		}
	}
	if err := paths.Err(); err != nil {
		return err
	}
	return cmd.Wait()
}

// Git may name tracked descendants of a deleted directory, symlink, cache
// or nested checkout. Never follow those entries to another tree.
func (s *workspaceFiles) gitParent(path string, checked map[string]bool) (bool, error) {
	if path == "." {
		return true, nil
	}
	if valid, ok := checked[path]; ok {
		return valid, nil
	}
	if err := s.ctx.Err(); err != nil {
		return false, err
	}
	ancestor, err := s.gitParent(filepath.Dir(path), checked)
	if err != nil {
		return false, err
	}
	valid := false
	if ancestor {
		info, err := s.root.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err == nil && info.IsDir() {
			skip, err := s.skipDir(path)
			if err != nil {
				return false, err
			}
			valid = !skip
		}
	}
	checked[path] = valid
	return valid, nil
}

func splitWorkspacePath(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return 0, nil, nil
}

func (s *workspaceFiles) skipDir(path string) (bool, error) {
	if hostgit.DisposableCacheDir(filepath.Base(path)) {
		return true, nil
	}
	_, err := s.root.Lstat(filepath.Join(path, ".git"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *workspaceFiles) walk(dir string) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	f, err := s.root.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		entries, readErr := f.ReadDir(128)
		for _, entry := range entries {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			if dir == "." && (name == ".git" || statepath.Reserved(name)) {
				continue
			}
			path := filepath.Join(dir, name)
			if err := s.count(); err != nil {
				return err
			}
			if entry.IsDir() {
				skip, err := s.skipDir(path)
				if err != nil {
					return err
				}
				if !skip {
					if err := s.walk(path); err != nil {
						return err
					}
				}
				continue
			}
			info, err := s.root.Lstat(path)
			if err != nil {
				return err
			}
			if err := s.add(path, info); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
