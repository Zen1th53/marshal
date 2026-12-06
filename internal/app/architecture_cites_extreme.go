//go:build !governed

package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/hostgit"
)

// verifyArchitectureCites resolves every file-line citation ("calc.py:2",
// "pkg/x.go:10-14") of a final architecture review at the reviewed head in
// the reviewed workspace: the path must be a regular file there (not a link
// or a submodule) and every cited line must exist. A cite that does not
// resolve refuses the review; its shape alone never counts as evidence.
// resolved are the cites that hold, sorted, for the store, which counts no
// other citation as evidence. Other references (offered evidence ids, whole
// files) are left to the store.
func verifyArchitectureCites(ctx context.Context, workspace, head string, refs [][]string) (resolved []string, err error) {
	cites := map[string]archconform.Cite{}
	var order []string
	for _, list := range refs {
		for _, ref := range list {
			if _, seen := cites[ref]; seen {
				continue
			}
			if archconform.MalformedCite(ref) {
				return nil, fmt.Errorf("architecture review cites %s, which is not a valid file line (lines start at 1 and a range runs forward)", ref)
			}
			cite, ok := archconform.ParseCite(ref)
			if !ok || cite.Start == 0 {
				continue
			}
			cites[ref] = cite
			order = append(order, ref)
		}
	}
	if len(order) == 0 {
		return nil, nil
	}
	if head == "" {
		return nil, fmt.Errorf("architecture review cites %s, but there is no reviewed commit to resolve it in", order[0])
	}
	texts := map[string]string{}
	regular := map[string]bool{}
	for _, ref := range order {
		file := cites[ref].Path
		if _, done := regular[file]; done {
			continue
		}
		regular[file] = false
		// Only a plain file of the reviewed tree counts: ls-tree names its
		// mode, so a link (120000), a submodule (160000) or a directory
		// does not resolve.
		listing, err := gitMarshalStdout(ctx, workspace, "ls-tree", "-z", "--full-tree", head, "--", file)
		if err != nil {
			return nil, fmt.Errorf("architecture review: the reviewed source cannot be read: %w", err)
		}
		entry, name, _ := strings.Cut(strings.TrimRight(listing, "\x00"), "\t")
		fields := strings.Fields(entry)
		if name != file || len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			continue
		}
		cmd, err := hostgit.Command(ctx, workspace, "cat-file", "blob", fields[2])
		if err != nil {
			return nil, err
		}
		// The exact blob bytes: a trimmed reply would drop trailing lines.
		text, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("architecture review: the reviewed source cannot be read: %w", err)
		}
		regular[file], texts[file] = true, string(text)
	}
	for _, ref := range order {
		cite := cites[ref]
		if why := cite.Resolve(texts[cite.Path], regular[cite.Path]); why != "" {
			return nil, fmt.Errorf("architecture review cites %s, which is not a line of the reviewed source: %s", ref, why)
		}
		resolved = append(resolved, ref)
	}
	sort.Strings(resolved)
	return resolved, nil
}
