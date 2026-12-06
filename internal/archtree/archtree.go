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
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math"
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
// reported unread, never read as empty. Files are read as a stream, and the
// engine reads large files a bounded number of bytes at a time
// (archconform.ReadBytes), so the limit is not what memory holds.
const ByteLimit = 16 << 20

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
	out, _, err := ReadBlobsWithin(ctx, dir, commit, files, limit, math.MaxInt64)
	return out, err
}

// ReadBlobsWithin is ReadBlobs for a caller that does not know the files'
// sizes and holds one read at a time: once the texts read would pass budget
// bytes, a file that does not fit is skipped as it arrives and returned in
// rest, to be asked for again. The first file is always read, so every call
// makes progress.
func ReadBlobsWithin(ctx context.Context, dir, commit string, files []string, limit, budget int64) (out Blobs, rest []string, err error) {
	out = Blobs{Texts: map[string]string{}, Unread: map[string]string{}}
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
		return out, nil, nil
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return out, nil, err
	}
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return out, nil, err
	}
	if err := cmd.Start(); err != nil {
		return out, nil, err
	}
	held := int64(0)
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
			if len(out.Texts) > 0 && size > budget-held {
				if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
					return fmt.Errorf("git cat-file: short object for %s", f)
				}
				rest = append(rest, f)
				continue
			}
			body := make([]byte, size+1)
			if _, err := io.ReadFull(r, body); err != nil {
				return fmt.Errorf("git cat-file: short object for %s", f)
			}
			out.Texts[f] = string(body[:size])
			held += size
		}
		return nil
	}()
	if readErr != nil {
		_, _ = io.Copy(io.Discard, pipe)
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return out, nil, readErr
	}
	if waitErr != nil {
		return out, nil, fmt.Errorf("%w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return out, rest, nil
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
	cmd, err := hostgit.Command(ctx, dir, "ls-tree", "-r", "-z", "-l", "--full-tree", commit)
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
		if !ok || len(fields) != 4 {
			return nil, fmt.Errorf("unexpected tree listing from git: %q", record)
		}
		// A submodule has no size ("-").
		size, _ := strconv.ParseInt(fields[3], 10, 64)
		out = append(out, archconform.TreeEntry{Path: name, Mode: fields[0], Blob: fields[2], Size: size})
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
//
// Every entry carries an object ID, so the snapshot's digest changes when
// any file's content does: a tracked file Git reports unmodified keeps the
// ID the index holds for it, and every other file is hashed here the way
// Git hashes a blob. A clean checkout with no untracked file therefore has
// the digest of its commit.
func WorkingTree(ctx context.Context, root string) (archconform.Tree, error) {
	names, inGit, err := workingFiles(ctx, root)
	if err != nil {
		return archconform.Tree{}, err
	}
	index := map[string]indexEntry{}
	modified := map[string]bool{}
	if inGit {
		if index, err = indexEntries(ctx, root); err != nil {
			return archconform.Tree{}, err
		}
		if modified, err = modifiedFiles(ctx, root); err != nil {
			return archconform.Tree{}, err
		}
	}
	newHash := sha1.New
	for _, e := range index {
		if len(e.blob) == sha256.Size*2 {
			newHash = sha256.New
		}
		break
	}
	entries := make([]archconform.TreeEntry, 0, len(names))
	for _, rel := range names {
		if err := ctx.Err(); err != nil {
			return archconform.Tree{}, err
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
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
		entry := archconform.TreeEntry{Path: rel, Mode: mode}
		if info.Mode().IsRegular() {
			entry.Size = info.Size()
		}
		tracked, known := index[rel]
		sameKind := known && (tracked.mode == mode || (strings.HasPrefix(tracked.mode, "100") && strings.HasPrefix(mode, "100")))
		switch {
		case mode == "160000":
			// A submodule is named by the commit the index pins.
			if known {
				entry.Blob = tracked.blob
			}
		case sameKind && !modified[rel]:
			entry.Mode, entry.Blob = tracked.mode, tracked.blob
		case mode == "120000":
			target, err := os.Readlink(full)
			if err != nil {
				return archconform.Tree{}, err
			}
			entry.Blob = blobID(newHash(), int64(len(target)), strings.NewReader(filepath.ToSlash(target)))
		default:
			file, err := os.Open(full)
			if err != nil {
				// A file that cannot be opened is listed and stays
				// unread; its ID says so, and nothing is guessed.
				entry.Blob = "unreadable"
				break
			}
			entry.Blob = blobID(newHash(), info.Size(), file)
			file.Close()
		}
		entries = append(entries, entry)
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

// blobID is the ID Git gives a blob of this content: the hash of a short
// header and the bytes. The content is streamed, never held whole.
func blobID(h hash.Hash, size int64, content io.Reader) string {
	fmt.Fprintf(h, "blob %d\x00", size)
	if _, err := io.Copy(h, content); err != nil {
		return "unreadable"
	}
	return hex.EncodeToString(h.Sum(nil))
}

type indexEntry struct{ mode, blob string }

// indexEntries reads the mode and object ID the index holds for every
// tracked file. A path with a merge conflict has no single ID and is left
// out, so it is hashed from disk.
func indexEntries(ctx context.Context, root string) (map[string]indexEntry, error) {
	raw, err := gitOutput(ctx, root, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	out := map[string]indexEntry{}
	conflicted := map[string]bool{}
	for _, record := range strings.Split(raw, "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("unexpected index listing from git: %q", record)
		}
		if fields[2] != "0" {
			conflicted[name] = true
			continue
		}
		out[name] = indexEntry{mode: fields[0], blob: fields[1]}
	}
	for name := range conflicted {
		delete(out, name)
	}
	return out, nil
}

// modifiedFiles are the tracked files whose content or mode on disk differs
// from the index, as Git itself decides it (it compares content where the
// file's times alone cannot tell).
func modifiedFiles(ctx context.Context, root string) (map[string]bool, error) {
	raw, err := gitOutput(ctx, root, "ls-files", "-z", "--modified")
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, name := range strings.Split(raw, "\x00") {
		if name != "" {
			out[name] = true
		}
	}
	return out, nil
}

// gitOutput runs one read-only git command in root and returns its output.
func gitOutput(ctx context.Context, root string, args ...string) (string, error) {
	cmd, err := hostgit.Command(ctx, root, args...)
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", errors.New(detail)
		}
		return "", err
	}
	return string(output), nil
}

// workingFiles lists the working tree's files as slash paths, and reports
// whether Git listed them (false when the directory is not a repository and
// was walked instead).
func workingFiles(ctx context.Context, root string) ([]string, bool, error) {
	cmd, err := hostgit.ListFilesCommand(ctx, root)
	var output []byte
	var stderr bytes.Buffer
	if err == nil {
		cmd.Stderr = &stderr
		output, err = cmd.Output()
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) || strings.Contains(stderr.String(), "not a git repository") {
			names, err := walkFiles(ctx, root)
			return names, false, err
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, false, errors.New(detail)
		}
		return nil, false, err
	}
	// Git exits successfully even when an unreadable directory makes its
	// untracked-file list incomplete. Keep its diagnostic, including the path.
	if detail := strings.TrimSpace(stderr.String()); detail != "" {
		return nil, false, errors.New(detail)
	}
	var out []string
	for _, rel := range strings.Split(string(output), "\x00") {
		if rel != "" {
			out = append(out, rel)
		}
	}
	return out, true, nil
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
