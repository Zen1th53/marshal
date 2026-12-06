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
	// sources are the in-scope source files, sorted.
	sources []string
	// goDirs maps a directory to the in-scope files that can supply a Go package.
	goDirs map[string][]string
	// pyDirs maps a directory to the in-scope Python files directly in it.
	pyDirs      map[string][]string
	modules     goIndex
	js          *jsIndex
	py          *pyIndex
	digest      string
	read        func([]string) (map[string]string, error)
	readImports func([]string, func(path, text, unread string)) error
}

// NewSnapshot indexes a tree under the exact scope and reads the manifests
// that decide how imports resolve (go.mod and the like). It reads no source.
func NewSnapshot(t Tree) (*Snapshot, error) { return newSnapshot(t, Scope{}, false) }

func newSnapshot(t Tree, scope Scope, legacyScope bool) (*Snapshot, error) {
	s := &Snapshot{commit: t.Commit, isFile: map[string]bool{}, isDir: map[string]bool{}, modes: map[string]string{},
		goDirs: map[string][]string{}, pyDirs: map[string][]string{}, read: t.Read, readImports: t.visitImports}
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
			if s.modes[f] != modeSubmodule && !goIgnoredBasename(f) {
				s.goDirs[path.Dir(f)] = append(s.goDirs[path.Dir(f)], f)
			}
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
	// A nil manifest marks an indexed path whose contents are unavailable
	// or invalid. Its absence would change how imports resolve.
	mods       map[string]*goMod
	works      map[string]*goWork
	standalone map[string]*goModuleSet
	workspace  map[string]*goModuleSet
}

func (s *Snapshot) readGoModules() error {
	s.modules = goIndex{
		byPath: map[string][]string{}, mods: map[string]*goMod{}, works: map[string]*goWork{},
		standalone: map[string]*goModuleSet{}, workspace: map[string]*goModuleSet{},
	}
	var manifests []string
	for _, f := range s.files {
		if !s.scope.Holds(f) {
			continue
		}
		switch path.Base(f) {
		case "go.mod":
			s.modules.mods[path.Dir(f)] = nil
		case "go.work":
			s.modules.works[path.Dir(f)] = nil
		default:
			continue
		}
		if s.modes[f] == "" {
			manifests = append(manifests, f)
		}
	}
	if s.read == nil {
		return nil
	}
	for start := 0; start < len(manifests); start += ReadChunk {
		chunk := manifests[start:min(start+ReadChunk, len(manifests))]
		texts, err := s.read(chunk)
		if err != nil {
			return err
		}
		for _, f := range chunk {
			dir := path.Dir(f)
			text, ok := texts[f]
			if !ok {
				continue
			}
			if path.Base(f) == "go.work" {
				s.modules.works[dir] = parseGoWork(f, text)
				continue
			}
			if mod := parseGoMod(f, text); mod != nil {
				s.modules.mods[dir] = mod
				if mod.file.Module != nil {
					name := mod.file.Module.Mod.Path
					s.modules.byPath[name] = append(s.modules.byPath[name], dir)
				}
			}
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
	for dir := range s.modules.mods {
		s.modules.standalone[dir] = s.newGoModuleSet([]string{dir}, nil)
	}
	for dir, work := range s.modules.works {
		if work != nil {
			s.modules.workspace[dir] = s.newGoModuleSet(work.uses, work)
		}
	}
	return nil
}

// moduleOf is the directory of the go.mod that holds a file: the nearest
// one at or above its directory. ok is false when no go.mod does.
func (s *Snapshot) moduleOf(file string) (dir string, ok bool) {
	for d := path.Dir(clean(file)); ; d = path.Dir(d) {
		if _, found := s.modules.mods[d]; found {
			return d, true
		}
		if d == "." || d == "/" {
			return "", false
		}
	}
}

// readAll reads paths in chunks of ReadChunk.
func readAll(read func([]string) (map[string]string, error), paths []string) (map[string]string, error) {
	out := map[string]string{}
	for start := 0; start < len(paths); start += ReadChunk {
		texts, err := read(paths[start:min(start+ReadChunk, len(paths))])
		if err != nil {
			return nil, err
		}
		for k, v := range texts {
			out[k] = v
		}
	}
	return out, nil
}
