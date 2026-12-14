package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/verification"
)

type finalRender func(string) (string, error)

func finalOutline(source string) string {
	var names []string
	if f, _ := parser.ParseFile(token.NewFileSet(), "", source, parser.SkipObjectResolution); f != nil {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.IsExported() {
					names = append(names, d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.IsExported() {
							names = append(names, s.Name.Name)
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								names = append(names, n.Name)
							}
						}
					}
				}
			}
		}
	}
	slices.Sort(names)
	return fmt.Sprintf("%d bytes, exported names: %s", len(source), strings.Join(names, ", "))
}

// Only source observations may be replaced. Contract text, approved tasks,
// required memory, criteria and proof are never interpreted as source.
func finalKnowledge(knowledge, diff string, hunks bool) (string, int, string) {
	const marker = "PROJECT KNOWLEDGE (current observations):\n"
	prefix, raw, ok := strings.Cut(knowledge, marker)
	if !ok {
		return knowledge, 0, ""
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return knowledge, 0, ""
	}
	var project map[string]json.RawMessage
	if json.Unmarshal(doc["project"], &project) != nil {
		return knowledge, 0, ""
	}
	files := map[string]bool{}
	var outlines strings.Builder
	for _, key := range []string{"purpose", "architecture"} {
		var sources []projectknowledge.SourceText
		if json.Unmarshal(project[key], &sources) != nil {
			continue
		}
		for i, s := range sources {
			if s.Truncated || s.Text == "" || s.Path == "" {
				continue
			}
			touched := strings.Contains(diff, " b/"+s.Path+"\n")
			if touched != hunks {
				continue
			}
			if touched {
				_, tail, ok := strings.Cut(diff, " b/"+s.Path+"\n")
				if !ok {
					continue
				}
				sources[i].Text, _, _ = strings.Cut(tail, "\ndiff --git ")
			} else {
				sources[i].Text = finalOutline(s.Text)
				if !files[s.Path] {
					fmt.Fprintf(&outlines, "%q %s\n", s.Path, sources[i].Text)
				}
			}
			files[s.Path] = true
		}
		project[key], _ = json.Marshal(sources)
	}
	if len(files) == 0 {
		return knowledge, 0, ""
	}
	doc["project"], _ = json.Marshal(project)
	data, _ := json.Marshal(doc)
	return prefix + marker + string(data) + "\n", len(files), outlines.String()
}

// The normal knowledge packet generally contains documentation and a
// component map, not the contents of the package. On overflow provide a
// compact index of the unchanged Go files alongside the changed files.
func (m *MarshalCLI) finalPackageOutlines(ctx context.Context, head, diff string) (string, int, error) {
	if m.Dir == "" || head == "" || diff == "" {
		return "", 0, nil
	}
	dirs, changed := map[string]bool{}, map[string]bool{}
	for line := range strings.SplitSeq(diff, "\n") {
		if !strings.HasPrefix(line, "diff --git ") {
			continue
		}
		_, name, ok := strings.Cut(line, " b/")
		if ok && !projectknowledge.DeniedSourcePath(name) {
			dirs[filepath.Dir(name)] = true
			changed[name] = true
		}
	}
	if len(dirs) == 0 {
		return "", 0, nil
	}
	cmd, err := hostgit.Command(ctx, m.Dir, "ls-tree", "-r", "-z", head, "--")
	if err != nil {
		return "", 0, err
	}
	tree, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("read final component inventory: %w", err)
	}
	root, err := os.OpenRoot(m.Dir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	var out strings.Builder
	count := 0
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(meta, "100") || !dirs[filepath.Dir(name)] || changed[name] || !strings.HasSuffix(name, ".go") || projectknowledge.DeniedSourcePath(name) {
			continue
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return "", 0, err
		}
		fmt.Fprintf(&out, "%q %s\n", name, finalOutline(string(data)))
		count++
	}
	return out.String(), count, nil
}

// Recall order is relevance order. Use record time, not position, when
// projecting the newest already-authorized notes. Bodies remain in recall.
func (m *MarshalCLI) finalRecentMemory(ctx context.Context, knowledge string) (string, error) {
	const marker = "PROJECT KNOWLEDGE (current observations):\n"
	prefix, raw, ok := strings.Cut(knowledge, marker)
	if !ok || m.runtime == nil || m.runtime.store == nil {
		return knowledge, nil
	}
	var doc map[string]json.RawMessage
	var recall RecallResponse
	if json.Unmarshal([]byte(raw), &doc) != nil || json.Unmarshal(doc["memory"], &recall) != nil || len(recall.Results) < 2 {
		return knowledge, nil
	}
	dates := map[string]time.Time{}
	for _, item := range recall.Results {
		record, err := m.runtime.store.GetMemoryV2(ctx, recall.Receipt.ProjectID, item.ID)
		if err != nil {
			return "", err
		}
		dates[item.ID] = record.CreatedAt
	}
	slices.SortStableFunc(recall.Results, func(a, b RecallItem) int { return dates[b.ID].Compare(dates[a.ID]) })
	doc["memory"], _ = json.Marshal(map[string]any{"results": recall.Results[:1], "older_omitted": len(recall.Results) - 1, "receipt_id": recall.Receipt.ReceiptID, "context": marshalKnowledgeRecallNote})
	data, err := json.Marshal(doc)
	return prefix + marker + string(data) + "\n", err
}

func (m *MarshalCLI) finalMaterial(ctx context.Context, instruction, input, schema, head, base string, proof *verification.RuntimeProof) (result *finalParts, err error) {
	p := &finalParts{original: instruction + input, schema: schema, sessions: map[string]bool{}}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	knowledge, err := m.turnKnowledge(ctx, instruction+input, schema)
	if err != nil {
		return nil, err
	}
	render, err := m.finalRenderer(ctx)
	if err != nil {
		return nil, err
	}
	fits := func(body string) (bool, error) {
		prefix := marshalStructuredResultPrompt(m.Provider, marshalRoleTurnMarker+body, schema)
		admitted, err := render(prefix)
		if errors.Is(err, projectcontext.ErrBudget) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if p.packet {
			// The complete admitted packet is stored unchanged. Measure the
			// actual wire representation of its path and fixed-size digest.
			admitted = finalPageReference(filepath.Join(p.dir, "packet-00000000000000000000.txt"), [32]byte{})
		}
		if m.Provider == "agy" {
			admitted = agyRolePrompt(admitted, schema, m.shortenedArchitecture(body), p.dir != "")
		}
		size, err := marshalEnvelopeSize(m.Provider, admitted, schema)
		return size <= marshalModelEnvelopeBytes, err
	}
	var diff string
	if proof != nil {
		diff = proof.Diff
	} else {
		diff, err = finalRunDiff(ctx, m.Dir, base, head)
		if err != nil {
			return nil, err
		}
	}
	outlined := 0
	// A file-backed diff may be much larger than its inline summary. Count
	// its encoded bytes separately before choosing a single assessment.
	try := func(body string) (bool, error) {
		ok, err := fits(body)
		if !ok || err != nil {
			return false, err
		}
		if diff != "" {
			if len(diff) > marshalModelEnvelopeBytes {
				return false, nil
			}
			ok, err = fits(instruction + diff)
			if !ok || err != nil {
				return false, err
			}
		}
		p.prompts = []string{body}
		return true, nil
	}
	withKnowledge := func(body string) string {
		if knowledge != "" {
			body += "\n" + knowledge
		}
		return body
	}
	if ok, e := try(withKnowledge(instruction + input)); ok || e != nil {
		return p, e
	}
	defer func() {
		if err == nil {
			service := m.service
			if service == nil && m.runtime != nil {
				service = m.runtime.Marshal()
			}
			if service == nil || service.RecordActivity == nil {
				return
			}
			service.RecordActivity(fmt.Sprintf("final check material shortened: %d files outlined", outlined))
		}
	}()
	outlines, n, err := m.finalPackageOutlines(ctx, head, diff)
	if err != nil {
		return nil, err
	}
	knowledge, observed, docs := finalKnowledge(knowledge, diff, false)
	outlined = observed + n
	note := fmt.Sprintf("Shortened material: %d files outlined. Read worktree files as needed.\n", outlined) + outlines
	if outlined > 0 {
		if ok, e := try(withKnowledge(note + instruction + input)); ok || e != nil {
			return p, e
		}
	}
	knowledge, touched, _ := finalKnowledge(knowledge, diff, true)
	note = fmt.Sprintf("Shortened material: %d files outlined, %d changed files shown as contextual hunks. Read worktree files as needed.\n", outlined, touched) + outlines
	if touched > 0 {
		if ok, e := try(withKnowledge(note + instruction + input)); ok || e != nil {
			return p, e
		}
	}
	if knowledge != "" {
		recent, e := m.finalRecentMemory(ctx, knowledge)
		if e != nil {
			return nil, e
		}
		if recent != knowledge {
			knowledge = recent
			if ok, e := try(withKnowledge(strings.Replace(note, "Read worktree", "Newest memory only. Read worktree", 1) + instruction + input)); ok || e != nil {
				return p, e
			}
		}
	}
	// Keep the exact full input available even when the newest list entry
	// alone cannot be carried inline. The file hash is part of each request.
	if err = p.directory(); err != nil {
		return nil, err
	}
	page := finalPage{path: filepath.Join(p.dir, "material.txt")}
	complete := instruction + input + "\n" + outlines + docs
	if proof == nil && diff != "" {
		complete += "\nBase-to-HEAD diff:\n" + diff
	}
	if security.RedactsSecrets {
		complete, _ = security.NewFirewall(security.FirewallConfig{}).Redact(complete)
	}
	ref, err := page.write(complete)
	if err != nil {
		return nil, err
	}
	p.pages = append(p.pages, page)
	prefix := fmt.Sprintf("Shortened material: %d files outlined, contextual diff, full lists and evidence in read-only material. Read worktree files as needed.\n%s\n%s\nHEAD %s\n", outlined, ref, instruction, head)
	// Keep optional knowledge while trying progressively shorter histories.
	var compact string
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(input), &doc) == nil {
		for _, key := range []string{"Tasks", "tasks", "checks", "diff_stat"} {
			var list []json.RawMessage
			if json.Unmarshal(doc[key], &list) != nil || len(list) < 2 {
				continue
			}
			for keep := len(list) / 2; keep > 0; keep /= 2 {
				doc[key], _ = json.Marshal(list[len(list)-keep:])
				doc[key+"_older_omitted"], _ = json.Marshal(len(list) - keep)
				data, err := json.Marshal(doc)
				if err != nil {
					return nil, err
				}
				compact = prefix + string(data)
				if ok, e := try(withKnowledge(compact)); ok || e != nil {
					return p, e
				}
			}
		}
	}
	if knowledge != "" {
		knowledge = marshalKnowledgeRecallNote
		body := note + docs + instruction + input
		if compact != "" {
			body = compact
		}
		if ok, e := try(withKnowledge(strings.Replace(body, "Read worktree", "Optional knowledge moved to recall. Read worktree", 1))); ok || e != nil {
			return p, e
		}
	}
	if len(diff) <= marshalModelEnvelopeBytes {
		if ok, e := try(prefix + diff); ok || e != nil {
			return p, e
		}
	}
	// If JSON escaping alone overflows even without a diff, retain the
	// admitted, redacted packet verbatim in a verified read-only page.
	ok, err := fits(prefix)
	if err != nil {
		return nil, err
	}
	if !ok {
		p.packet = true
		if ok, e := fits(prefix); e != nil {
			return nil, e
		} else if !ok {
			prefix = ref
			if ok, e := fits(prefix); e != nil {
				return nil, e
			} else if !ok {
				return nil, errors.New("required review context leaves no space for the evidence reference")
			}
		}
		if len(diff) <= marshalModelEnvelopeBytes {
			if ok, e := try(prefix + diff); ok || e != nil {
				return p, e
			}
		}
	}
	p.prompts, err = finalGroups(diff, func(start int, chunk string) string {
		return fmt.Sprintf("%sAssess the entire result, focusing on diff bytes [%d,%d) of %d. Read the complete material for surrounding context.\n%s", prefix, start, start+len(chunk), len(diff), chunk)
	}, fits)
	if err != nil {
		return nil, err
	}
	if len(p.prompts) == 0 {
		return nil, errors.New("missing final review coverage")
	}
	return p, nil
}
