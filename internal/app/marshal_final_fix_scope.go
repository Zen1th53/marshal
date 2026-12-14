package app

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Match whole identifiers so refusing "net" never selects "net-admin".
const componentCitationID = "[\"'`]?([a-z0-9_.-]+)[\"'`]?"

var refusedComponent = regexp.MustCompile(`(?i)\bcomponent(s?)[: \t]+` + componentCitationID)
var nextRefusedComponent = regexp.MustCompile(`(?i)^(?:\s*,\s*(?:and\s+)?|\s+and\s+)` + componentCitationID)

func refusedParts(c projectcontext.Contract, points []string) []string {
	var ids []string
	add := func(id string) {
		for _, part := range c.Components {
			if !part.Removed && part.ID == strings.TrimSuffix(id, ".") && !slices.Contains(ids, part.ID) {
				ids = append(ids, part.ID)
			}
		}
	}
	for _, point := range points {
		for _, match := range refusedComponent.FindAllStringSubmatchIndex(point, -1) {
			add(point[match[4]:match[5]])
			if match[2] == match[3] { // Singular citation.
				continue
			}
			rest := point[match[1]:]
			for {
				next := nextRefusedComponent.FindStringSubmatch(rest)
				if next == nil {
					break
				}
				add(next[1])
				rest = rest[len(next[0]):]
			}
		}
	}
	return ids
}

func refusedOwner(m *archconform.Map, parts []string, file string) bool {
	for _, owner := range m.Owners(file) {
		for _, part := range parts {
			if m.Contains(part, owner) {
				return true
			}
		}
	}
	return false
}

// Locations are data, never pathspecs or commands. Keep quoted filenames
// together and discard line and column suffixes before resolving short names.
var refusalToken = regexp.MustCompile("`([^`\\n]+)`|\\\"([^\\\"\\n]+)\\\"|'([^'\\n]+)'|[^\\s()<>\\[\\]{},;`\\\"']+")
var fileLocation = regexp.MustCompile(`(:[0-9]+([-:][0-9]+)*|#L[0-9]+(-L?[0-9]+)?)$`)

func namedFixFiles(points []string, tree []archconform.TreeEntry, m *archconform.Map, parts []string) []string {
	files := map[string]bool{}
	byBase := map[string][]string{}
	for _, entry := range tree {
		files[entry.Path] = true
		base := path.Base(entry.Path)
		byBase[base] = append(byBase[base], entry.Path)
	}
	var out []string
	for _, token := range refusalToken.FindAllString(strings.Join(points, "\n"), -1) {
		name := strings.TrimRight(strings.TrimLeft(token, "\"`',:!?"), "\"`'.,:!?")
		name = strings.TrimPrefix(fileLocation.ReplaceAllString(name, ""), "./")
		if !marshal.ValidScopePath(name) || strings.ContainsAny(name, "\x00*?") {
			continue
		}
		if files[name] {
			out = append(out, name)
			continue
		}
		var candidates, local []string
		for _, file := range byBase[path.Base(name)] {
			if strings.HasSuffix(file, "/"+name) {
				candidates = append(candidates, file)
				if refusedOwner(m, parts, file) {
					local = append(local, file)
				}
			}
		}
		switch {
		case len(local) == 1:
			out = append(out, local[0])
		case len(candidates) == 1:
			out = append(out, candidates[0])
		case len(candidates) == 0 && !strings.ContainsAny(name, " \t") && (strings.Contains(name, "/") || path.Ext(name) != ""):
			out = append(out, name)
		}
	}
	return out
}

func (s *MarshalService) finalFixScope(ctx context.Context, id string, r marshal.Run, p plan.ExecutionPlan, fix *marshal.Task) error {
	c, err := s.runtime.finalFixContract(ctx, p)
	if err != nil {
		return err
	}
	m := archconform.NewMap(c)
	parts := refusedParts(c, fix.Criteria)
	var tree []archconform.TreeEntry
	if head := r.Pause.RefusedHead; head != "" {
		tree, err = archtree.List(ctx, s.Repository, head)
		if err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	add := func(file string) {
		if seen[file] || !marshal.ValidScopePath(file) {
			return
		}
		seen[file] = true
		fix.Files = append(fix.Files, file)
		for _, owner := range m.Owners(file) {
			if !slices.Contains(fix.Components, owner) {
				fix.Components = append(fix.Components, owner)
			}
		}
	}
	// Only inferred scope excludes configuration files. Explicit citations
	// and prior changes still go through the separate consent checks.
	addInferred := func(file string) {
		if !marshal.OpenScopeExcluded(file) {
			add(file)
		}
	}
	for _, file := range namedFixFiles(fix.Criteria, tree, m, parts) {
		add(file)
	}
	// Expand directories and direct-file selectors against the refused
	// commit. A nested component can have a more specific owner.
	dirs := map[string]bool{}
	for _, entry := range tree {
		for dir := path.Dir(entry.Path); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
		if refusedOwner(m, parts, entry.Path) {
			addInferred(entry.Path)
		}
	}
	for _, part := range c.Components {
		if !part.Removed && slices.Contains(parts, part.ID) {
			for _, file := range part.Paths {
				if _, selector := projectcontext.DirectFiles(file); !selector && !dirs[file] {
					addInferred(file)
				}
			}
		}
	}
	for _, old := range r.Tasks {
		h, err := s.Store.GetMarshalHandIn(ctx, id, old.PlanTaskID, MarshalReviewAttempt(old))
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			return err
		}
		for _, file := range h.Value.FilesTouched {
			add(file)
		}
		for _, file := range old.Files {
			lower := strings.ToLower(file)
			if err != nil || strings.Contains(lower, "test") || strings.Contains(lower, "memory") || strings.Contains(lower, "spec.") {
				addInferred(strings.TrimSuffix(file, "/"))
			}
		}
	}
	if len(fix.Files) == 0 {
		return errors.New("final check fix has no project files")
	}
	return nil
}

// A new component file can be absent from the refused tree. Only actual
// touched paths, independently owned by a refused part, can extend the plan.
func (s *MarshalService) rebuildFinalFixScope(ctx context.Context, id string, r marshal.Run, rev int64, i int, h marshal.HandIn) (bool, error) {
	t := r.Tasks[i]
	if t.PlanTaskID != r.FinalFixTask || r.FinalFixWidened || t.State != marshal.Dispatched || r.State == marshal.AwaitingUser || r.CommandFence != "" {
		return false, nil
	}
	var extra []string
	for _, file := range h.FilesTouched {
		if !marshal.InScope(t, file) {
			if !marshal.ValidScopePath(file) || marshal.OpenScopeExcluded(file) {
				return false, nil
			}
			extra = append(extra, file)
		}
	}
	if len(extra) == 0 {
		return false, nil
	}
	binding, err := s.resolveApprovedDeliveryBinding(ctx, r, false)
	if err != nil {
		return false, err
	}
	p := binding.Plan
	c, err := s.runtime.finalFixContract(ctx, p)
	if err != nil {
		return false, err
	}
	m := archconform.NewMap(c)
	parts := refusedParts(c, t.Criteria)
	for _, file := range extra {
		if !refusedOwner(m, parts, file) {
			return false, nil
		}
	}
	if err := s.checkGoverningIntegrity(ctx, id, r); err != nil {
		return false, err
	}
	j := slices.IndexFunc(p.Tasks, func(pt plan.Task) bool { return pt.ID == t.PlanTaskID })
	if j < 0 || p.State != plan.StateApproved || !slices.Equal(p.Tasks[j].Paths, t.Files) {
		return false, model.ErrConflict
	}
	if err := pinPriorResult(ctx, s.Repository, id, t.PlanTaskID, h.ResultCommit); err != nil {
		return false, err
	}
	t.Files = append(slices.Clone(t.Files), extra...)
	for _, part := range parts {
		if !slices.Contains(t.Components, part) {
			t.Components = append(t.Components, part)
		}
	}
	t.ResultCommit = ""
	t.HandInNote = ""
	p.Tasks[j].Paths = t.Files
	p.Graph, err = plan.BuildGraph(p.Tasks)
	if err != nil {
		return false, err
	}
	r.Tasks = slices.Clone(r.Tasks)
	if err = marshal.SetTaskState(&r.Tasks[i], marshal.Returned); err != nil {
		return false, err
	}
	_, err = s.sealFinalFix(ctx, id, r, rev, p, t, "", extra)
	return err == nil, err
}
