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
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/hostgit"
)

// ByteLimit bounds ordinary text reads, including manifests and source anchors.
const ByteLimit = 512 << 10

// ImportByteLimit bounds the source text passed to the import extractor, one
// file at a time. A larger file is reported unread.
const ImportByteLimit = 16 << 20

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
	err := visitBlobs(ctx, dir, commit, files, limit, func(path, text, unread string) {
		if unread != "" {
			out.Unread[path] = unread
		} else {
			out.Texts[path] = text
		}
	})
	return out, err
}

// VisitImportBlobs streams the named files at commit to the import extractor.
// The visitor consumes each file before the next read and receives the reason
// for unread files. Paths absent at commit are omitted.
func VisitImportBlobs(ctx context.Context, dir, commit string, paths []string, visit func(path, text, unread string)) error {
	return visitBlobs(ctx, dir, commit, paths, ImportByteLimit, visit)
}

func visitBlobs(ctx context.Context, dir, commit string, files []string, limit int64, visit func(path, text, unread string)) error {
	var input strings.Builder
	for _, f := range files {
		// A name with a line break cannot be asked for on a line of its
		// own; it stays unread instead of shifting every later reply.
		if strings.ContainsAny(f, "\r\n") {
			continue
		}
		input.WriteString(commit + ":" + f + "\n")
	}
	if input.Len() == 0 {
		return scanBlobs(nil, files, limit, visit)
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return err
	}
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readErr := scanBlobs(bufio.NewReaderSize(pipe, 64<<10), files, limit, visit)
	if readErr != nil {
		_, _ = io.Copy(io.Discard, pipe)
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return readErr
	}
	if waitErr != nil {
		return fmt.Errorf("%w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func scanBlobs(r *bufio.Reader, files []string, limit int64, visit func(path, text, unread string)) error {
	limit = min(limit, ImportByteLimit)
	buffer := make([]byte, 32<<10)
	for _, f := range files {
		if strings.ContainsAny(f, "\r\n") {
			visit(f, "", "its name has a line break")
			continue
		}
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
		var text, unread string
		switch {
		case header[1] != "blob":
			unread = "not a regular file"
		case size > limit:
			unread = LargerThan(limit)
		}
		if unread != "" {
			_, err = io.CopyN(io.Discard, r, size)
		} else {
			var body strings.Builder
			body.Grow(int(size))
			_, err = io.CopyBuffer(&body, io.LimitReader(r, size), buffer)
			if err == nil && int64(body.Len()) != size {
				err = io.ErrUnexpectedEOF
			}
			text = body.String()
		}
		if err != nil {
			return fmt.Errorf("git cat-file: short object for %s", f)
		}
		if b, err := r.ReadByte(); err != nil || b != '\n' {
			return fmt.Errorf("git cat-file: missing object separator for %s", f)
		}
		visit(f, text, unread)
	}
	return nil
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
		ReadImports: func(paths []string, visit func(path, text, unread string)) error {
			return VisitImportBlobs(ctx, dir, commit, paths, visit)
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
// Regular files are hashed from their disk bytes, including tracked files
// whose index flags or Git filters can hide changes. A file that exceeds
// the read limit or is unavailable has an entry with an unread reason.
func WorkingTree(ctx context.Context, root string) (archconform.Tree, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return archconform.Tree{}, err
	}
	defer dir.Close()
	rootInfo, err := dir.Stat(".")
	if err != nil {
		return archconform.Tree{}, err
	}
	names, inGit, err := workingFiles(ctx, dir)
	if err != nil {
		return archconform.Tree{}, err
	}
	index := map[string]indexEntry{}
	if inGit {
		if index, err = indexEntries(ctx, root); err != nil {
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

	files := make([]string, 0, len(names))
	entries := make([]archconform.TreeEntry, 0, len(names))
	listed := make(map[string]workingEntry, len(names))
	buffer := make([]byte, 32<<10)
	walk := &workingDirs{root: dir}
	defer walk.close()
	for _, rel := range names {
		if err := ctx.Err(); err != nil {
			return archconform.Tree{}, err
		}
		if _, seen := listed[rel]; seen {
			continue
		}
		info, err := walk.lstat(rel)
		tracked := index[rel]
		missing := errors.Is(err, fs.ErrNotExist)
		if missing && !tracked.hidden {
			continue // still in the index, deleted on disk
		}
		e := workingEntry{TreeEntry: archconform.TreeEntry{Path: rel, Mode: "100644"}}
		switch {
		case missing:
			e.unread = "an index flag hides changes and the working-tree file is absent"
			e.Unavailable = e.unread
		case err != nil:
			e.unread = unreadWorkingPath(err)
			e.Unavailable = e.unread
		case info.Mode()&os.ModeSymlink != 0:
			e.Mode = "120000"
			target, err := walk.readlink(rel)
			if err != nil {
				e.unread = "cannot read the symbolic link"
				break
			}
			e.Blob, err = textBlobID(ctx, newHash(), target, buffer)
			if err != nil {
				return archconform.Tree{}, err
			}
		case info.IsDir() && tracked.mode == "160000":
			e.Mode, e.Blob = tracked.mode, tracked.blob
			e.unread = "submodule"
		case !info.Mode().IsRegular():
			e.unread = "not a regular file"
		default:
			if info.Mode()&0o111 != 0 {
				e.Mode = "100755"
			}
			e.size = info.Size()
			if e.size > ImportByteLimit {
				e.unread = LargerThan(ImportByteLimit)
				break
			}
			var why string
			e.Blob, why = hashWorkingFile(ctx, walk, rel, info, newHash(), buffer)
			if err := ctx.Err(); err != nil {
				return archconform.Tree{}, err
			}
			e.unread = why
		}
		if e.Blob == "" {
			e.Blob = "unreadable: " + e.unread
		}
		entries = append(entries, e.TreeEntry)
		files = append(files, rel)
		listed[rel] = e
	}

	visitFiles := func(paths []string, limit int64, visit func(path, text, why string)) error {
		if err := ctx.Err(); err != nil || len(paths) == 0 {
			return err
		}
		dir, err := os.OpenRoot(root)
		if err != nil {
			return err
		}
		defer dir.Close()
		currentRoot, err := dir.Stat(".")
		if err != nil {
			return err
		}
		if !os.SameFile(rootInfo, currentRoot) {
			return errors.New("the repository root changed during the architecture scan")
		}
		walk := &workingDirs{root: dir}
		defer walk.close()
		buffer := make([]byte, 32<<10)
		for _, rel := range paths {
			if err := ctx.Err(); err != nil {
				return err
			}
			e, ok := listed[rel]
			if !ok {
				continue
			}
			if e.unread != "" {
				visit(rel, "", e.unread)
				continue
			}
			if e.size > limit {
				visit(rel, "", LargerThan(limit))
				continue
			}
			text, readErr := readWorkingEntry(ctx, walk, e, limit, buffer)
			if err := ctx.Err(); err != nil {
				return err
			}
			id, err := textBlobID(ctx, newHash(), text, buffer)
			if err != nil {
				return err
			}
			// Never let a draft carry a digest for bytes other than those
			// it parsed. A scan interrupted by an edit must be restarted.
			if readErr != nil || id != e.Blob {
				return fmt.Errorf("%s changed or became unreadable during the architecture scan", rel)
			}
			visit(rel, text, "")
		}
		return ctx.Err()
	}

	var mu sync.Mutex
	unread := map[string]string{}
	return archconform.Tree{Files: files, Entries: entries,
		Read: func(paths []string) (map[string]string, error) {
			out := make(map[string]string, len(paths))
			err := visitFiles(paths, ByteLimit, func(path, text, why string) {
				if why == "" {
					out[path] = text
				} else {
					mu.Lock()
					unread[path] = why
					mu.Unlock()
				}
			})
			if err != nil {
				return nil, err
			}
			return out, nil
		},
		ReadImports: func(paths []string, visit func(path, text, unread string)) error {
			return visitFiles(paths, ImportByteLimit, visit)
		},
		Unread: func(p string) string {
			mu.Lock()
			defer mu.Unlock()
			if why := listed[p].unread; why != "" {
				return why
			}
			return unread[p]
		}}, ctx.Err()
}

type workingEntry struct {
	archconform.TreeEntry
	size   int64
	unread string
}

var (
	errInvalidWorkingPath = errors.New("invalid repository path")
	errSymlinkParent      = errors.New("a parent directory is a symbolic link")
	errNonDirectoryParent = errors.New("a parent path is not a directory")
)

func unreadWorkingPath(err error) string {
	switch {
	case errors.Is(err, errInvalidWorkingPath):
		return errInvalidWorkingPath.Error()
	case errors.Is(err, errSymlinkParent):
		return errSymlinkParent.Error()
	case errors.Is(err, errNonDirectoryParent):
		return errNonDirectoryParent.Error()
	default:
		return "the working-tree path cannot be examined"
	}
}

// LstatWorkingPath checks every parent before looking up the entry. Root
// confines all operations even if a directory is replaced during the scan.
func LstatWorkingPath(root *os.Root, rel string) (fs.FileInfo, error) {
	if !fs.ValidPath(rel) || rel == "." {
		return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errInvalidWorkingPath}
	}
	for i := range len(rel) {
		if rel[i] != '/' {
			continue
		}
		info, err := root.Lstat(filepath.FromSlash(rel[:i]))
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errSymlinkParent}
		}
		if !info.IsDir() {
			return nil, &fs.PathError{Op: "lstat", Path: rel, Err: errNonDirectoryParent}
		}
	}
	return root.Lstat(filepath.FromSlash(rel))
}

func openWorkingFile(root workingFS, rel string, info fs.FileInfo) (*os.File, error) {
	f, err := root.open(rel)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		f.Close()
		return nil, errors.New("the file changed before it could be opened")
	}
	return f, nil
}

func readWorkingEntry(ctx context.Context, root workingFS, e workingEntry, limit int64, buffer []byte) (string, error) {
	info, err := root.lstat(e.Path)
	if err != nil {
		return "", err
	}
	if e.Mode == "120000" {
		return root.readlink(e.Path)
	}
	if !info.Mode().IsRegular() || info.Size() != e.size {
		return "", errors.New("the file's type or size changed")
	}
	return readWorkingFile(ctx, root, e.Path, info, limit, buffer)
}

// ReadWorkingBlob reads one regular file in the repository, with the same
// confinement and byte limit the snapshot uses for source anchors.
func ReadWorkingBlob(ctx context.Context, root, rel string) (string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	info, err := LstatWorkingPath(dir, rel)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	return readWorkingFile(ctx, rootFS{dir}, rel, info, ByteLimit, make([]byte, 32<<10))
}

func readWorkingFile(ctx context.Context, root workingFS, rel string, info fs.FileInfo, limit int64, buffer []byte) (string, error) {
	if info.Size() > limit {
		return "", errors.New(LargerThan(limit))
	}
	f, err := openWorkingFile(root, rel, info)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var body strings.Builder
	body.Grow(int(info.Size()))
	n, err := copyWorkingFile(ctx, &body, f, info.Size()+1, buffer)
	if err != nil {
		return "", err
	}
	if n != info.Size() {
		return "", errors.New("the file's size changed during the read")
	}
	return body.String(), nil
}

func hashWorkingFile(ctx context.Context, root workingFS, rel string, info fs.FileInfo, h hash.Hash, buffer []byte) (blob, unread string) {
	f, err := openWorkingFile(root, rel, info)
	if err != nil {
		return "", "cannot be read"
	}
	defer f.Close()
	fmt.Fprintf(h, "blob %d\x00", info.Size())
	n, err := copyWorkingFile(ctx, h, f, info.Size()+1, buffer)
	if err != nil || n != info.Size() {
		return "", "cannot be read in full at its listed size"
	}
	return hex.EncodeToString(h.Sum(nil)), ""
}

func textBlobID(ctx context.Context, h hash.Hash, text string, buffer []byte) (string, error) {
	fmt.Fprintf(h, "blob %d\x00", len(text))
	if _, err := copyWorkingFile(ctx, h, strings.NewReader(text), int64(len(text)), buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyWorkingFile(ctx context.Context, dst io.Writer, src io.Reader, limit int64, buffer []byte) (int64, error) {
	r := &io.LimitedReader{R: contextReader{ctx, src}, N: limit}
	n, err := io.CopyBuffer(dst, r, buffer)
	if err != nil {
		return n, err
	}
	return n, ctx.Err()
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type indexEntry struct {
	mode, blob string
	hidden     bool // assume-unchanged or skip-worktree
}

// indexEntries reads the mode and object ID the index holds for every
// tracked file. A path with a merge conflict has no single ID and is left
// out, so it is hashed from disk.
func indexEntries(ctx context.Context, root string) (map[string]indexEntry, error) {
	raw, err := gitOutput(ctx, root, "ls-files", "-z", "--stage", "-v")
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
		if !ok || len(fields) != 4 || len(fields[0]) != 1 {
			return nil, fmt.Errorf("unexpected index listing from git: %q", record)
		}
		if fields[3] != "0" {
			conflicted[name] = true
			continue
		}
		flag := fields[0][0]
		out[name] = indexEntry{mode: fields[1], blob: fields[2], hidden: flag == 'S' || flag >= 'a' && flag <= 'z'}
	}
	for name := range conflicted {
		delete(out, name)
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
func workingFiles(ctx context.Context, root *os.Root) ([]string, bool, error) {
	cmd, err := hostgit.ListFilesCommand(ctx, root.Name())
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

func walkFiles(ctx context.Context, root *os.Root) ([]string, error) {
	var out []string
	err := fs.WalkDir(root.FS(), ".", func(file string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if file != "." && walkSkips[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		out = append(out, file)
		return nil
	})
	return out, err
}
