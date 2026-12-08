package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// ArchitectureSourceDiscovery is bounded cold-start observation data. It has
// no acceptance, usable-context, plan or dispatch semantics.
type ArchitectureSourceDiscovery struct {
	Root      string   `json:"source_root"`
	Entries   []string `json:"entries"`
	Truncated bool     `json:"truncated,omitempty"`
	Note      string   `json:"note,omitempty"`
	Trust     string   `json:"trust"`
}

func discoverArchitectureSource(ctx context.Context, root string) (ArchitectureSourceDiscovery, error) {
	if err := ctx.Err(); err != nil {
		return ArchitectureSourceDiscovery{}, err
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return ArchitectureSourceDiscovery{}, model.ErrPolicyDenied
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return ArchitectureSourceDiscovery{}, model.ErrPolicyDenied
	}
	source, err := os.OpenRoot(root)
	if err != nil {
		return ArchitectureSourceDiscovery{}, err
	}
	defer source.Close()
	directory, err := source.Open(".")
	if err != nil {
		return ArchitectureSourceDiscovery{}, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil && err != io.EOF {
		return ArchitectureSourceDiscovery{}, err
	}
	out := ArchitectureSourceDiscovery{Root: root, Entries: []string{}, Trust: "unaccepted_source_discovery_data_only"}
	ignored := gitIgnoredPaths(ctx, root)
	// Breadth-first so a large subtree does not hide its siblings, and a
	// per-folder cap so one huge folder cannot use the whole budget.
	const maxEntries = 768
	const maxTopLevel = 128
	const maxPerFolder = 48
	var pending []string
	appendEntries := func(parent string, entries []os.DirEntry, limit int) {
		kept := make([]os.DirEntry, 0, len(entries))
		for _, entry := range entries {
			path := filepath.Join(parent, entry.Name())
			if strings.HasPrefix(entry.Name(), ".") || marshalArchitecturePath(path) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() && architectureDependencyDirs[entry.Name()] {
				continue
			}
			rel := filepath.ToSlash(path)
			if ignored[rel] || entry.IsDir() && ignored[rel+"/"] {
				continue
			}
			kept = append(kept, entry)
		}
		// Folders first: they are the source areas; then by name.
		slices.SortFunc(kept, func(a, b os.DirEntry) int {
			if a.IsDir() != b.IsDir() {
				if a.IsDir() {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name(), b.Name())
		})
		if len(kept) > limit {
			kept = kept[:limit]
			out.Truncated = true
			if parent == "" {
				out.Note = fmt.Sprintf("the project root has more than %d entries; only the first %d (folders first, then by name) are listed", limit, limit)
			}
		}
		for _, entry := range kept {
			path := filepath.Join(parent, entry.Name())
			if len(out.Entries) >= maxEntries {
				out.Truncated = true
				break
			}
			out.Entries = append(out.Entries, filepath.ToSlash(path))
			if entry.IsDir() {
				pending = append(pending, path)
			}
		}
	}
	appendEntries("", entries, maxTopLevel)
	for len(pending) > 0 && len(out.Entries) < maxEntries {
		if err := ctx.Err(); err != nil {
			return ArchitectureSourceDiscovery{}, err
		}
		path := pending[0]
		pending = pending[1:]
		dir, readErr := source.Open(path)
		if readErr != nil {
			out.Truncated = true
			continue
		}
		children, readErr := dir.ReadDir(4096)
		_ = dir.Close()
		out.Truncated = out.Truncated || readErr != nil && readErr != io.EOF
		appendEntries(path, children, maxPerFolder)
	}
	out.Truncated = out.Truncated || len(pending) > 0
	if err := ctx.Err(); err != nil {
		return ArchitectureSourceDiscovery{}, err
	}
	return out, nil
}

// architectureDependencyDirs are well-known dependency and build folders that
// are never source architecture, even outside a git repository.
var architectureDependencyDirs = map[string]bool{
	"node_modules": true, "vendor": true, "target": true, "venv": true, "dist": true,
	"build": true, "__pycache__": true, "site-packages": true, "bower_components": true,
}

// gitIgnoredPaths returns the paths git ignores (wholly ignored folders end
// with "/"). It is empty when root is not a git work tree or git is missing.
func gitIgnoredPaths(ctx context.Context, root string) map[string]bool {
	out := map[string]bool{}
	cmd, err := hostgit.Command(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return out
	}
	data, err := cmd.Output()
	if err != nil {
		return out
	}
	for _, item := range strings.Split(string(data), "\x00") {
		if item != "" {
			out[item] = true
		}
	}
	return out
}

// marshalArchitecturePath identifies Marshal's runtime state and project defaults.
func marshalArchitecturePath(path string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	if slices.Contains(defaultProjectFiles, path) {
		return true
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == statepath.DirName || segment == statepath.OtherDirName {
			return true
		}
	}
	return false
}

// MarshalArchitectureDiscoveryContext is wired only to the review model. It
// never returns recalled semantic facts or calls a derived-index constructor.
func (r *Runtime) MarshalArchitectureDiscoveryContext(ctx context.Context, root, _ string) (string, error) {
	if r == nil || root != r.layout.Root {
		return "", model.ErrPolicyDenied
	}
	discovery, err := discoverArchitectureSource(ctx, root)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(discovery)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("COLD START SOURCE DISCOVERY (data only; no planning, implementation or dispatch permission):\n%s\n", data), nil
}
