// Package archtree reads one snapshot of a project for the architecture
// engine: the files of a commit from Git objects, or the working tree from
// disk. Both give the same archconform.Tree, with every path's mode, so
// creating an architecture (working tree) and checking it (a commit) read
// the project the same way. The package is edition-neutral and runs no
// project code.
package archtree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/hostgit"
)

// ByteLimit is the largest source file whose text is read. A larger file is
// reported unread, never read as empty.
const ByteLimit = 512 << 10

// Blobs is what one read of files found.
type Blobs struct {
	// Texts are the files read whole.
	Texts map[string]string
	// Unread are files that exist but were not read, with the reason: larger
	// than the byte limit, not a regular file, or a name that cannot be
	// asked for. A file that does not exist is in neither map.
	Unread map[string]string
}

// ReadBlobs reads files at commit with one git cat-file process, streaming
// its output: a blob over limit is skipped as it arrives and never held in
// memory. Anything else that fails is an error, never a file read as empty.
func ReadBlobs(ctx context.Context, dir, commit string, files []string, limit int64) (Blobs, error) {
	out := Blobs{Texts: map[string]string{}, Unread: map[string]string{}}
	var input strings.Builder
	asked := make([]string, 0, len(files))
	for _, f := range files {
		// A name with a line break cannot be asked for on a line of its
		// own; it stays unread instead of shifting every later reply.
		if strings.ContainsAny(f, "\r\n") {
			out.Unread[f] = "its name has a line break"
			continue
		}
		asked = append(asked, f)
		input.WriteString(commit + ":" + f + "\n")
	}
	if len(asked) == 0 {
		return out, nil
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return out, err
	}
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return out, err
	}
	if err := cmd.Start(); err != nil {
		return out, err
	}
	readErr := func() error {
		r := bufio.NewReaderSize(pipe, 64<<10)
		for _, f := range asked {
			line, err := r.ReadString('\n')
			if err != nil {
				return fmt.Errorf("git cat-file ended before %s", f)
			}
			line = strings.TrimSuffix(line, "\n")
			if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
				continue
			}
			header := strings.Fields(line)
			if len(header) != 3 {
				return fmt.Errorf("git cat-file: unexpected reply for %s: %s", f, line)
			}
			size, err := strconv.ParseInt(header[2], 10, 64)
			if err != nil || size < 0 {
				return fmt.Errorf("git cat-file: bad size for %s", f)
			}
			if header[1] != "blob" || size > limit {
				if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
					return fmt.Errorf("git cat-file: short object for %s", f)
				}
				if header[1] != "blob" {
					out.Unread[f] = "not a regular file"
				} else {
					out.Unread[f] = LargerThan(limit)
				}
				continue
			}
			body := make([]byte, size+1)
			if _, err := io.ReadFull(r, body); err != nil {
				return fmt.Errorf("git cat-file: short object for %s", f)
			}
			out.Texts[f] = string(body[:size])
		}
		return nil
	}()
	if readErr != nil {
		_, _ = io.Copy(io.Discard, pipe)
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return out, readErr
	}
	if waitErr != nil {
		return out, fmt.Errorf("%w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// LargerThan is the reason a file over the byte limit is unread.
func LargerThan(limit int64) string {
	if limit >= 1<<20 && limit%(1<<20) == 0 {
		return fmt.Sprintf("larger than %d MiB", limit>>20)
	}
	return fmt.Sprintf("larger than %d KiB", limit>>10)
}

// List lists every entry of a commit's tree with its mode and object ID.
func List(ctx context.Context, dir, commit string) ([]archconform.TreeEntry, error) {
	cmd, err := hostgit.Command(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cannot list the files of %s: %w: %s", commit, err, strings.TrimSpace(stderr.String()))
	}
	var out []archconform.TreeEntry
	for _, record := range strings.Split(string(raw), "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("unexpected tree listing from git: %q", record)
		}
		out = append(out, archconform.TreeEntry{Path: name, Mode: fields[0], Blob: fields[2]})
	}
	return out, nil
}

// Commit is the tree of one commit, read from Git objects only.
func Commit(ctx context.Context, dir, commit string) (archconform.Tree, error) {
	entries, err := List(ctx, dir, commit)
	if err != nil {
		return archconform.Tree{}, err
	}
	return FromEntries(ctx, dir, commit, entries), nil
}

// FromEntries is the tree of a commit whose entries are already listed.
func FromEntries(ctx context.Context, dir, commit string, entries []archconform.TreeEntry) archconform.Tree {
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		files = append(files, e.Path)
	}
	var mu sync.Mutex
	unread := map[string]string{}
	return archconform.Tree{Commit: commit, Files: files, Entries: entries,
		Read: func(paths []string) (map[string]string, error) {
			blobs, err := ReadBlobs(ctx, dir, commit, paths, ByteLimit)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			for f, why := range blobs.Unread {
				unread[f] = why
			}
			mu.Unlock()
			return blobs.Texts, nil
		},
		Unread: func(p string) string {
			mu.Lock()
			defer mu.Unlock()
			return unread[p]
		}}
}

// walkSkips are directories a walk of a project that is not a Git
// repository never enters: no scope holds anything in them.
var walkSkips = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, archconform.StateDir: true}

// WorkingTree is the project as it is on disk: every tracked file and every
// untracked file Git's standard ignores do not hide (every file, when the
// directory is not a Git repository). Files are read from disk; a symbolic
// link is listed as one and never followed outside the tree.
func WorkingTree(ctx context.Context, root string) (archconform.Tree, error) {
	names, err := workingFiles(ctx, root)
	if err != nil {
		return archconform.Tree{}, err
	}
	entries := make([]archconform.TreeEntry, 0, len(names))
	for _, rel := range names {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // still in the index, deleted on disk
		}
		if err != nil {
			return archconform.Tree{}, err
		}
		mode := "100644"
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			mode = "120000"
		case info.IsDir():
			mode = "160000" // a submodule's checkout
		case !info.Mode().IsRegular():
			continue
		case info.Mode()&0o111 != 0:
			mode = "100755"
		}
		entries = append(entries, archconform.TreeEntry{Path: rel, Mode: mode})
	}
	files := make([]string, 0, len(entries))
	modes := make(map[string]string, len(entries))
	for _, e := range entries {
		files = append(files, e.Path)
		modes[e.Path] = e.Mode
	}
	var mu sync.Mutex
	unread := map[string]string{}
	note := func(p, why string) {
		mu.Lock()
		unread[p] = why
		mu.Unlock()
	}
	return archconform.Tree{Files: files, Entries: entries,
		Read: func(paths []string) (map[string]string, error) {
			out := make(map[string]string, len(paths))
			for _, rel := range paths {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				full := filepath.Join(root, filepath.FromSlash(rel))
				switch modes[rel] {
				case "120000":
					// As Git stores it: the link's text is its target.
					if target, err := os.Readlink(full); err == nil {
						out[rel] = filepath.ToSlash(target)
					}
					continue
				case "160000":
					note(rel, "not a regular file")
					continue
				}
				info, err := os.Lstat(full)
				if err != nil || !info.Mode().IsRegular() {
					if err == nil {
						note(rel, "not a regular file")
					}
					continue
				}
				if info.Size() > ByteLimit {
					note(rel, LargerThan(ByteLimit))
					continue
				}
				data, err := os.ReadFile(full)
				if err != nil {
					note(rel, "cannot be read")
					continue
				}
				out[rel] = string(data)
			}
			return out, nil
		},
		Unread: func(p string) string {
			mu.Lock()
			defer mu.Unlock()
			return unread[p]
		}}, nil
}

// workingFiles lists the working tree's files as slash paths.
func workingFiles(ctx context.Context, root string) ([]string, error) {
	cmd, err := hostgit.ListFilesCommand(ctx, root)
	var output []byte
	var stderr bytes.Buffer
	if err == nil {
		cmd.Stderr = &stderr
		output, err = cmd.Output()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) || strings.Contains(stderr.String(), "not a git repository") {
			return walkFiles(ctx, root)
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, errors.New(detail)
		}
		return nil, err
	}
	// Git exits successfully even when an unreadable directory makes its
	// untracked-file list incomplete. Keep its diagnostic, including the path.
	if detail := strings.TrimSpace(stderr.String()); detail != "" {
		return nil, errors.New(detail)
	}
	var out []string
	for _, rel := range strings.Split(string(output), "\x00") {
		if rel != "" {
			out = append(out, rel)
		}
	}
	return out, nil
}

func walkFiles(ctx context.Context, root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(walkErr, fs.ErrPermission) {
			return filepath.SkipDir
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if file != root && walkSkips[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out, err
}
