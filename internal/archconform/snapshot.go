package archconform

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"sort"
	"strings"
)

// TreeEntry is one path of a tree with its Git mode and object ID.
type TreeEntry struct {
	Path string `json:"path"`
	// Mode is the Git file mode: "100644" or "100755" for a regular file,
	// "120000" for a symbolic link and "160000" for a submodule.
	Mode string `json:"mode,omitempty"`
	Blob string `json:"blob,omitempty"`
	// Size is the file's size in bytes, 0 when the tree does not say. It
	// only shapes how files are read together; it is not part of the
	// snapshot's digest.
	Size int64 `json:"size,omitempty"`
}

const (
	modeSymlink   = "120000"
	modeSubmodule = "160000"
)

// Snapshot is what Marshal knows about one tree before it reads any source:
// which files exist, which of them are in scope, and how the tree names its
// own code. Every checkable fact (ownership, import targets, dependencies)
// is computed from one Snapshot, so creating an architecture and checking it
// can never disagree about the tree.
type Snapshot struct {
	commit string
	scope  Scope
	// files are every path of the tree outside Marshal's state folder,
	// sorted.
	files  []string
	isFile map[string]bool
	isDir  map[string]bool
	modes  map[string]string // only for entries that are not regular files
	sizes  map[string]int64  // only for entries whose size the tree gives
	// sources are the in-scope source files, sorted.
	sources []string
	// goDirs maps a directory to the in-scope Go files directly in it.
	goDirs map[string][]string
	// pyDirs maps a directory to the in-scope Python files directly in it.
	pyDirs  map[string][]string
	modules goIndex
	js      *jsIndex
	py      *pyIndex
	digest  string
	read    func([]string) (map[string]string, error)
	unread  func(string) string
}

// NewSnapshot indexes a tree under the exact scope and reads the manifests
// that decide how imports resolve (go.mod and the like). It reads no source.
func NewSnapshot(t Tree) (*Snapshot, error) { return newSnapshot(t, Scope{}, false) }

func newSnapshot(t Tree, scope Scope, legacyScope bool) (*Snapshot, error) {
	s := &Snapshot{commit: t.Commit, isFile: map[string]bool{}, isDir: map[string]bool{}, modes: map[string]string{}, sizes: map[string]int64{},
		goDirs: map[string][]string{}, pyDirs: map[string][]string{}, read: t.Read, unread: t.Unread}
	entries := t.Entries
	if len(entries) == 0 {
		entries = make([]TreeEntry, 0, len(t.Files))
		for _, f := range t.Files {
			entries = append(entries, TreeEntry{Path: f})
		}
	}
	hash := sha256.New()
	sorted := make([]TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e.Path == "" {
			continue
		}
		e.Path = clean(e.Path)
		if e.Path == StateDir || strings.HasPrefix(e.Path, StateDir+"/") {
			continue
		}
		sorted = append(sorted, e)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for _, e := range sorted {
		if s.isFile[e.Path] {
			continue
		}
		s.files = append(s.files, e.Path)
		s.isFile[e.Path] = true
		if e.Mode == modeSymlink || e.Mode == modeSubmodule {
			s.modes[e.Path] = e.Mode
		}
		if e.Size > 0 {
			s.sizes[e.Path] = e.Size
		}
		for d := path.Dir(e.Path); d != "." && d != "/" && !s.isDir[d]; d = path.Dir(d) {
			s.isDir[d] = true
		}
		hash.Write([]byte(e.Mode + " " + e.Blob + "\t" + e.Path + "\n"))
	}
	s.isDir["."] = true
	s.digest = "sha256:" + hex.EncodeToString(hash.Sum(nil))
	if legacyScope {
		s.scope = scope
	} else {
		s.scope = NewScope(s.files)
	}
	for _, f := range s.files {
		if !s.scope.InScope(f) {
			continue
		}
		s.sources = append(s.sources, f)
		switch strings.ToLower(path.Ext(f)) {
		case ".go":
			s.goDirs[path.Dir(f)] = append(s.goDirs[path.Dir(f)], f)
		case ".py":
			s.pyDirs[path.Dir(f)] = append(s.pyDirs[path.Dir(f)], f)
		}
	}
	if err := s.readGoModules(); err != nil {
		return nil, err
	}
	if err := s.readJSIndex(); err != nil {
		return nil, err
	}
	if err := s.readPyIndex(); err != nil {
		return nil, err
	}
	return s, nil
}

// Commit is the commit the snapshot was taken at ("" for a working tree).
func (s *Snapshot) Commit() string { return s.commit }

// Digest identifies the tree: a hash over every path with its mode and
// object ID, in path order.
func (s *Snapshot) Digest() string { return s.digest }

// Scope is the scope the snapshot holds its files to.
func (s *Snapshot) Scope() Scope { return s.scope }

// Files are every path of the tree, sorted.
func (s *Snapshot) Files() []string { return s.files }

// Sources are the in-scope source files, sorted.
func (s *Snapshot) Sources() []string { return s.sources }

// IsFile reports whether a path is a file of the tree.
func (s *Snapshot) IsFile(p string) bool { return s.isFile[clean(p)] }

// IsDir reports whether a path is a directory of the tree.
func (s *Snapshot) IsDir(p string) bool { return s.isDir[clean(p)] }

// Modules maps each Go module path of the tree to its directory, as the
// gates compare it between two commits.
func (s *Snapshot) Modules() GoModules {
	out := GoModules{}
	for module, dirs := range s.modules.byPath {
		out[module] = dirs[0]
	}
	return out
}

// goIndex is how a tree's Go modules name each other.
type goIndex struct {
	// byPath maps a module path to the directories declaring it, the
	// shallowest first.
	byPath map[string][]string
	// byDir maps a go.mod's directory to its module path.
	byDir map[string]string
	// replaces maps a go.mod's directory to the module paths its replace
	// directives point at a local directory.
	replaces map[string]map[string]string
	// works are the directories a go.work uses, by the go.work's directory.
	works map[string][]string
}

func (s *Snapshot) readGoModules() error {
	s.modules = goIndex{byPath: map[string][]string{}, byDir: map[string]string{}, replaces: map[string]map[string]string{}, works: map[string][]string{}}
	var manifests []string
	for _, f := range s.files {
		if base := path.Base(f); (base == "go.mod" || base == "go.work") && s.scope.Holds(f) && s.modes[f] == "" {
			manifests = append(manifests, f)
		}
	}
	if len(manifests) == 0 || s.read == nil {
		return nil
	}
	texts, err := s.readAll(manifests)
	if err != nil {
		return err
	}
	for _, f := range manifests {
		dir := path.Dir(f)
		text, ok := texts[f]
		if !ok {
			continue
		}
		if path.Base(f) == "go.work" {
			s.modules.works[dir] = goWorkUses(text, dir)
			continue
		}
		mod := parseGoMod(text, dir)
		if mod.module == "" {
			continue
		}
		s.modules.byDir[dir] = mod.module
		s.modules.byPath[mod.module] = append(s.modules.byPath[mod.module], dir)
		if len(mod.replaces) > 0 {
			s.modules.replaces[dir] = mod.replaces
		}
	}
	for module, dirs := range s.modules.byPath {
		sort.Slice(dirs, func(i, j int) bool {
			if a, b := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/"); a != b {
				return a < b
			}
			return dirs[i] < dirs[j]
		})
		s.modules.byPath[module] = dirs
	}
	return nil
}

// moduleOf is the directory of the go.mod that holds a file: the nearest
// one at or above its directory. ok is false when no go.mod does.
func (s *Snapshot) moduleOf(file string) (dir string, ok bool) {
	for d := path.Dir(clean(file)); ; d = path.Dir(d) {
		if _, found := s.modules.byDir[d]; found {
			return d, true
		}
		if d == "." || d == "/" {
			return "", false
		}
	}
}

// ReadBytes bounds the text one read holds, where the tree gives file
// sizes: with large files in it, a read ends before it would pass this many
// bytes, so they are never all in memory together.
const ReadBytes = 64 << 20

// chunks splits paths into reads of at most ReadChunk files and at most
// ReadBytes of text. A file larger than that is a read of its own.
func (s *Snapshot) chunks(paths []string) [][]string { return chunkPaths(paths, s.sizes) }

// chunkPaths is chunks over the sizes a tree gave; a path with no size
// counts as nothing.
func chunkPaths(paths []string, sizes map[string]int64) [][]string {
	var out [][]string
	start, bytes := 0, int64(0)
	for i, f := range paths {
		size := sizes[f]
		if i > start && (i-start == ReadChunk || bytes+size > ReadBytes) {
			out = append(out, paths[start:i])
			start, bytes = i, 0
		}
		bytes += size
	}
	if start < len(paths) {
		out = append(out, paths[start:])
	}
	return out
}

// readAll reads paths chunk by chunk and returns every text. It is for
// manifests, which are few and small.
func (s *Snapshot) readAll(paths []string) (map[string]string, error) {
	out := map[string]string{}
	for _, chunk := range s.chunks(paths) {
		texts, err := s.read(chunk)
		if err != nil {
			return nil, err
		}
		for k, v := range texts {
			out[k] = v
		}
	}
	return out, nil
}
