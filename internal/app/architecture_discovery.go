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

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// ArchitectureSourceDiscovery is bounded cold-start observation data. It has
// no acceptance, usable-context, plan or dispatch semantics.
type ArchitectureSourceDiscovery struct {
	Root      string   `json:"source_root"`
	Entries   []string `json:"entries"`
	Truncated bool     `json:"truncated,omitempty"`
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
	entries, err := directory.ReadDir(129)
	if err != nil && err != io.EOF {
		return ArchitectureSourceDiscovery{}, err
	}
	if len(entries) > 128 {
		return ArchitectureSourceDiscovery{}, model.ErrPolicyDenied
	}
	out := ArchitectureSourceDiscovery{Root: root, Entries: []string{}, Trust: "unaccepted_source_discovery_data_only"}
	// Breadth-first so a large subtree does not hide its siblings.
	const maxEntries = 768
	var pending []string
	appendEntries := func(parent string, entries []os.DirEntry) {
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, entry := range entries {
			path := filepath.Join(parent, entry.Name())
			if strings.HasPrefix(entry.Name(), ".") || marshalArchitecturePath(path) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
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
	appendEntries("", entries)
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
		children, readErr := dir.ReadDir(maxEntries + 1)
		_ = dir.Close()
		out.Truncated = out.Truncated || len(children) > maxEntries || readErr != nil && readErr != io.EOF
		appendEntries(path, children)
	}
	out.Truncated = out.Truncated || len(pending) > 0
	if err := ctx.Err(); err != nil {
		return ArchitectureSourceDiscovery{}, err
	}
	return out, nil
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
