package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// MaxBytes is the largest file that is read.
const MaxBytes = 4 << 20

// File is one file of the project.
type File struct {
	Path   string // relative to the project folder, with slashes
	Size   int64
	Stamp  int64 // changes when the file is written; 0 at a commit
	Source bool  // code, not text or pictures
}

// Tree is the project's files at one moment.
type Tree struct {
	Files    []File
	observed map[string][32]byte
	each     func(ctx context.Context, paths []string, visit func(path string, data []byte, problem string)) error
}

// Each reads the named files in order. A file that cannot be read is visited
// with the reason.
func (t *Tree) Each(ctx context.Context, paths []string, visit func(path string, data []byte, problem string)) error {
	if t.observed == nil {
		return t.each(ctx, paths, visit)
	}
	return t.each(ctx, paths, func(path string, data []byte, problem string) {
		if problem == "" {
			t.observed[path] = sha256.Sum256(data)
		}
		visit(path, data, problem)
	})
}

// Watch records the content of files read through Each while drawing a map.
// The caller reads the tree sequentially until it checks the result.
func (t *Tree) Watch() {
	t.observed = make(map[string][32]byte)
}

// Matches checks source and configuration paths and the bytes used by the drawing, even when
// an edit preserved both the size and the modification time.
func (t *Tree) Matches(ctx context.Context, now *Tree, relevant func(string) bool) (bool, error) {
	// Ignore unrelated files that appear or disappear during a drawing.
	inputs := func(list []File) []string {
		var names []string
		for _, f := range list {
			if _, read := t.observed[f.Path]; read || f.Source || relevant(f.Path) {
				names = append(names, f.Path)
			}
		}
		return names
	}
	if !slices.Equal(inputs(t.Files), inputs(now.Files)) {
		return false, nil
	}
	var paths []string
	for _, f := range t.Files {
		if _, ok := t.observed[f.Path]; ok {
			paths = append(paths, f.Path)
		}
	}
	same := true
	err := now.Each(ctx, paths, func(path string, data []byte, problem string) {
		if problem != "" || sha256.Sum256(data) != t.observed[path] {
			same = false
		}
	})
	return same, err
}

// Folder lists the files as they are in the folder now. In a Git project these
// are the tracked files and the new ones that Git does not ignore.
func Folder(ctx context.Context, folder string) (*Tree, error) {
	paths, err := Names(ctx, folder)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	dirs := directoryWalk{roots: []*os.Root{root}}
	defer dirs.close()
	t := &Tree{each: Reader(folder)}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parent, name, err := dirs.parent(p)
		if err != nil {
			continue
		}
		info, err := parent.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue // deleted, a link, or another repository inside this one
		}
		t.Files = append(t.Files, File{Path: p, Size: info.Size(), Stamp: info.ModTime().UnixNano(), Source: isSource(p)})
	}
	return t, nil
}

// Reader visits a list of files in the folder without listing the project again.
func Reader(folder string) func(context.Context, []string, func(string, []byte, string)) error {
	return func(ctx context.Context, paths []string, visit func(string, []byte, string)) error {
		if len(paths) == 0 {
			return nil
		}
		root, err := os.OpenRoot(folder)
		if err != nil {
			return err
		}
		dirs := directoryWalk{roots: []*os.Root{root}}
		defer dirs.close()
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, err := dirs.read(p)
			if err != nil {
				visit(p, nil, err.Error())
				continue
			}
			visit(p, data, "")
		}
		return nil
	}
}

// directoryWalk keeps the common ancestors of consecutive paths open for
// one pass. Each component is checked before descent, even on a cache hit
// for its parent. Bound the number of descriptors for very deep projects.
type directoryWalk struct {
	roots []*os.Root
	parts []string
}

func (d *directoryWalk) close() {
	for _, r := range d.roots {
		r.Close()
	}
}

func (d *directoryWalk) parent(p string) (*os.Root, string, error) {
	if !fs.ValidPath(p) || p == "." {
		return nil, "", fmt.Errorf("%q is not a path inside the project", p)
	}
	dir, name := path.Split(p)
	depth := 0
	for part := range strings.SplitSeq(dir, "/") {
		if part == "" {
			break
		}
		if depth == 32 {
			return d.roots[0], filepath.FromSlash(p), nil
		}
		if depth == len(d.parts) || d.parts[depth] != part {
			for _, r := range d.roots[depth+1:] {
				r.Close()
			}
			d.roots = d.roots[:depth+1]
			d.parts = d.parts[:depth]
			parent := d.roots[depth]
			info, err := parent.Lstat(part)
			if err != nil {
				return nil, "", err
			}
			if !info.IsDir() {
				return nil, "", fmt.Errorf("%s is not a directory", part)
			}
			child, err := parent.OpenRoot(part)
			if err != nil {
				return nil, "", err
			}
			d.roots = append(d.roots, child)
			d.parts = append(d.parts, part)
		}
		depth++
	}
	return d.roots[depth], name, nil
}

func (d *directoryWalk) read(p string) ([]byte, error) {
	if Hidden(p) {
		return nil, fmt.Errorf("%s is not shown: it is private or not part of the project's code", p)
	}
	parent, name, err := d.parent(p)
	if err != nil {
		return nil, err
	}
	f, err := openBelow(parent, name)
	if err != nil {
		return nil, err
	}
	return readFile(f, p)
}

// Names lists the paths of Folder without looking at the files, which is much
// faster. Some may be deleted or links; IsFile tells.
func Names(ctx context.Context, folder string) ([]string, error) {
	paths, err := list(ctx, folder)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Compact(paths), Hidden), nil
}

// IsFile tells whether a path of Names is a file that is there.
func IsFile(folder, p string) bool {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(filepath.FromSlash(p))
	return err == nil && info.Mode().IsRegular()
}

// Read returns one file of the folder. It never leaves the folder, follows no
// link and opens no file that Hidden names.
func Read(folder, p string) ([]byte, error) {
	f, err := open(folder, p)
	if err != nil {
		return nil, err
	}
	return readFile(f, p)
}

func readFile(f *os.File, p string) ([]byte, error) {
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", p, MaxBytes>>20)
	}
	return data, nil
}

// Hash is the same for the same content. Like Read it never leaves the folder, but
// it takes a file of any size.
func Hash(folder, p string) (string, error) {
	f, err := open(folder, p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func open(folder, p string) (*os.File, error) {
	if !fs.ValidPath(p) || p == "." {
		return nil, fmt.Errorf("%q is not a path inside the project", p)
	}
	if Hidden(p) {
		return nil, fmt.Errorf("%s is not shown: it is private or not part of the project's code", p)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openBelow(root, p)
}

func openBelow(root *os.Root, p string) (*os.File, error) {
	for i := range len(p) + 1 {
		if i < len(p) && p[i] != '/' {
			continue
		}
		info, err := root.Lstat(filepath.FromSlash(p[:i]))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, missing(p)
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a link and is not followed", p[:i])
		}
		if i == len(p) && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file", p)
		}
	}
	return root.Open(filepath.FromSlash(p))
}

// missing is a file that is not there. It reads as a sentence for the user, and
// errors.Is still knows it as fs.ErrNotExist.
type missing string

func (p missing) Error() string { return string(p) + " does not exist" }

func (p missing) Unwrap() error { return fs.ErrNotExist }

// list names candidates, sorted. Links and folders may still be among them.
func list(ctx context.Context, folder string) ([]string, error) {
	if inGit(folder) {
		out, err := git(ctx, folder, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err == nil && len(out) > 0 {
			paths := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
			sort.Strings(paths)
			return paths, nil
		}
		if err != nil && !errors.Is(err, exec.ErrNotFound) {
			return nil, err
		}
		// No Git on this computer, or the folder is one that Git ignores.
	}
	var paths []string
	err := filepath.WalkDir(folder, func(name string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			if name == folder {
				return err
			}
			return nil // a folder that may not be read is left out
		}
		rel, err := filepath.Rel(folder, name)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); d.IsDir() {
			if rel != "." && Hidden(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		paths = append(paths, rel)
		return nil
	})
	sort.Strings(paths)
	return paths, err
}

func inGit(folder string) bool {
	for {
		// A worktree can have a .git file. A .git directory needs HEAD.
		at := filepath.Join(folder, ".git")
		if info, err := os.Stat(at); err == nil {
			if !info.IsDir() {
				return true
			}
			if _, err := os.Lstat(filepath.Join(at, "HEAD")); err == nil {
				return true
			}
		}
		father := filepath.Dir(folder)
		if father == folder {
			return false
		}
		folder = father
	}
}

var hiddenFolders = map[string]bool{
	".git": true, ".marshal": true, ".marshal-extreme": true, ".claude": true, ".codex": true, ".opencode": true,
	".ssh": true, ".aws": true, ".gnupg": true, "node_modules": true, "vendor": true, "__pycache__": true,
}

var hiddenFiles = map[string]bool{
	"credentials": true, "credentials.json": true, ".netrc": true, ".npmrc": true, ".pypirc": true, ".git-credentials": true,
}

// Hidden reports whether a path is never shown: sign-in files and keys, state
// folders of tools, and code that belongs to others.
func Hidden(p string) bool {
	if strings.ContainsAny(p, "\r\n\x00") || !utf8.ValidString(p) {
		return true
	}
	lower := strings.ToLower(p)
	for part := range strings.SplitSeq(lower, "/") {
		if hiddenFolders[part] {
			return true
		}
	}
	base := path.Base(lower)
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return base != ".env.example" && base != ".env.dist"
	}
	return hiddenFiles[base] || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")
}

var sourceEndings = map[string]bool{}

func init() {
	for ending := range strings.FieldsSeq(".go .js .jsx .mjs .cjs .ts .tsx .mts .cts .vue .svelte .py .php .rb .rs .java .kt .kts .scala .swift .c .h .cc .cpp .cxx .hpp .m .mm .cs .fs .dart .ex .exs .erl .hs .lua .pl .r .jl .sh .bash .zsh .sql .css .scss .less .html .twig .proto .graphql .tf .zig") {
		sourceEndings[ending] = true
	}
}

func isSource(p string) bool { return sourceEndings[strings.ToLower(path.Ext(p))] }
