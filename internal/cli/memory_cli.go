package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func (c command) memory(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: memory subcommand required (status, remember, write, recall, show, list, candidates, promote, confirm, edit, reject, tombstone, review-legacy, audit)", model.ErrInvalid)
	}

	sub := args[0]
	subArgs := args[1:]

	runtime, err := app.Open(ctx, c.root)
	if err != nil {
		return err
	}
	defer runtime.Close()
	st := runtime.Store()
	memoryService := runtime.Memory()
	operator := authz.Principal{ID: "cli-operator", Role: authz.Role{Name: "operator", Authorities: []authz.Authority{authz.AuthorityPolicyAdmin}}}

	projectID, err := currentProjectID(ctx, st)
	if err != nil {
		return err
	}

	switch sub {
	case "status":
		report, err := runtime.MemoryStatusReport(ctx, projectID)
		if err != nil {
			return err
		}
		return c.print(report, report.MemoryStatusLine())

	case "remember", "write":
		return c.memoryRemember(ctx, runtime, projectID, subArgs)

	case "recall":
		query := strings.Join(subArgs, " ")
		res, err := memoryService.Recall(ctx, operator, app.RecallRequest{ProjectID: projectID, Query: query})
		if err != nil {
			return err
		}
		human := fmt.Sprintf("recall query=%q results=%d", query, len(res.Results))
		for _, item := range res.Results {
			human += fmt.Sprintf("\n%s %s %s", item.ID, item.Lifecycle, item.Title)
		}
		return c.print(res, human)

	case "show":
		if len(subArgs) == 0 {
			return fmt.Errorf("%w: memory show requires a memory ID", model.ErrInvalid)
		}
		rec, err := st.GetMemoryV2(ctx, projectID, subArgs[0])
		if err != nil {
			return err
		}
		return c.print(rec, fmt.Sprintf("%s %s %s", rec.ID, rec.Lifecycle, rec.Title))

	case "list":
		return c.memoryList(ctx, runtime, subArgs)

	case "confirm":
		return c.memoryConfirm(ctx, runtime, subArgs)

	case "edit":
		return c.memoryEdit(ctx, runtime, subArgs)

	case "reject":
		return c.memoryReject(ctx, runtime, subArgs)

	case "review-legacy":
		return c.memoryReviewLegacy(ctx, runtime, subArgs)

	case "candidates":
		records, err := st.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: projectID, Lifecycle: model.MemoryCandidate})
		if err != nil {
			return err
		}
		res := map[string]any{"items": records}
		human := fmt.Sprintf("memory candidates count=%d", len(records))
		for _, r := range records {
			human += fmt.Sprintf("\n%s %s %s", r.ID, r.Lifecycle, r.Title)
		}
		return c.print(res, human)

	case "promote":
		memID, dryRun := parseMemoryID(subArgs)
		if memID == "" {
			return fmt.Errorf("%w: memory promote requires a memory ID", model.ErrInvalid)
		}
		if dryRun {
			return c.print(map[string]any{"action": "memory.promote", "memory_id": memID, "dry_run": true, "status": "DRY_RUN"}, fmt.Sprintf("promote dry-run memory_id=%s", memID))
		}
		promoted, err := memoryService.Promote(ctx, operator, app.PromoteRequest{ProjectID: projectID, MemoryID: memID})
		if err != nil {
			return err
		}
		return c.print(map[string]any{"action": "memory.promote", "memory_id": memID, "status": "PROMOTED_OK", "revision": promoted.Revision}, fmt.Sprintf("promoted memory_id=%s revision=%d", memID, promoted.Revision))

	case "tombstone":
		return c.memoryTombstone(ctx, runtime, subArgs)

	case "audit":
		records, err := st.ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: projectID})
		if err != nil {
			return err
		}
		res := map[string]any{"subcommand": "audit", "status": "OK", "items": records}
		human := fmt.Sprintf("memory audit count=%d", len(records))
		for _, r := range records {
			human += fmt.Sprintf("\n%s %s digest=%s", r.ID, r.Lifecycle, r.ContentDigest)
		}
		return c.print(res, human)

	default:
		return fmt.Errorf("%w: unknown memory subcommand %q", model.ErrInvalid, sub)
	}
}

func currentProjectID(ctx context.Context, st *store.Store) (string, error) {
	project, err := st.Project(ctx)
	if err != nil {
		return "", err
	}
	return project.ID, nil
}

func (c command) memoryRemember(ctx context.Context, runtime *app.Runtime, projectID string, args []string) error {
	title := ""
	body := ""
	kind := model.MemoryKindSemantic
	seenKind := false
	var category model.MemoryCategory
	var rest []string
	for _, a := range args {
		if strings.HasPrefix(a, "--kind=") {
			kind = model.MemoryKind(strings.TrimPrefix(a, "--kind="))
			seenKind = true
			continue
		}
		if strings.HasPrefix(a, "--category=") {
			parsed, ok := model.ParseMemoryCategory(strings.TrimPrefix(a, "--category="))
			if !ok {
				return fmt.Errorf("%w: invalid memory category %q; valid categories: decision, requirement, preference, architecture, done, note", model.ErrInvalid, strings.TrimPrefix(a, "--category="))
			}
			category = parsed
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) < 2 {
		return fmt.Errorf("%w: memory remember requires TITLE and BODY arguments", model.ErrInvalid)
	}
	title = rest[0]
	body = strings.Join(rest[1:], " ")
	if !kind.IsValid() {
		if seenKind {
			return fmt.Errorf("%w: invalid memory kind %q; valid kinds: working, semantic, episodic, decision, procedural, finding, handoff, checkpoint, failure", model.ErrInvalid, kind)
		}
		kind = model.MemoryKindSemantic
	}
	if category != "" && !seenKind {
		kind = category.Kind()
	}
	// This explicit local operator command is the review decision. A plain
	// MemoryService.Remember only stages a volatile proposal in a runtime, so
	// returning success from that path loses the entry when the CLI exits.
	control, err := runtime.OpenLocalControl(ctx)
	if err != nil {
		return err
	}
	rec, err := runtime.CommandRemember(control.Context(ctx), app.RememberRequest{ProjectID: projectID, ScopeID: projectID, Title: title, Body: body, Kind: kind, Category: category})
	if err != nil {
		return err
	}
	return c.print(map[string]any{"id": rec.ID, "status": "REMEMBERED", "lifecycle": rec.Lifecycle}, fmt.Sprintf("remembered memory_id=%s", rec.ID))
}

func parseMemoryID(args []string) (string, bool) {
	memID := ""
	dryRun := false
	for _, a := range args {
		if a == "--dry-run" {
			dryRun = true
		} else if !strings.HasPrefix(a, "-") && memID == "" {
			memID = a
		}
	}
	return memID, dryRun
}

func filterMemoryByQuery(records []model.MemoryRecordV2, query string) []map[string]any {
	q := strings.ToLower(strings.TrimSpace(query))
	results := []map[string]any{}
	for _, rec := range records {
		if rec.Lifecycle == model.MemoryTombstoned {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(rec.Title), q) && !strings.Contains(strings.ToLower(rec.Body), q) {
			continue
		}
		results = append(results, map[string]any{
			"id":        rec.ID,
			"title":     rec.Title,
			"kind":      rec.Kind,
			"lifecycle": rec.Lifecycle,
			"authority": rec.Authority,
		})
	}
	return results
}

// memoryFlags splits "ID --name=value --switch" arguments.
type memoryFlags struct {
	id       string
	values   map[string]string
	switches map[string]bool
}

func parseMemoryFlags(args []string, valueNames, switchNames []string) (memoryFlags, error) {
	f := memoryFlags{values: map[string]string{}, switches: map[string]bool{}}
	known := map[string]bool{}
	for _, n := range valueNames {
		known[n] = true
	}
	switches := map[string]bool{}
	for _, n := range switchNames {
		switches[n] = true
	}
	for _, a := range args {
		if !strings.HasPrefix(a, "--") {
			if f.id != "" {
				return f, fmt.Errorf("%w: unexpected argument %q", model.ErrInvalid, a)
			}
			f.id = strings.TrimSpace(a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		switch {
		case hasValue && known[name]:
			f.values[name] = value
		case !hasValue && switches[name]:
			f.switches[name] = true
		default:
			return f, fmt.Errorf("%w: unknown or malformed option %q", model.ErrInvalid, a)
		}
	}
	return f, nil
}

func (f memoryFlags) category() (model.MemoryCategory, error) {
	raw, ok := f.values["category"]
	if !ok {
		return "", nil
	}
	c, valid := model.ParseMemoryCategory(raw)
	if !valid {
		return "", fmt.Errorf("%w: invalid memory category %q; valid categories: decision, requirement, preference, architecture, done, note", model.ErrInvalid, raw)
	}
	return c, nil
}

func memoryIdempotencyKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// memoryOwnerControl opens the local owner context every owner command uses.
func memoryOwnerControl(ctx context.Context, runtime *app.Runtime) (context.Context, error) {
	control, err := runtime.OpenLocalControl(ctx)
	if err != nil {
		return nil, err
	}
	return control.Context(ctx), nil
}

// memoryReadBinding returns the revision and digest the command binds: the
// given --revision/--digest pair, or the current row's.
func memoryReadBinding(ctx context.Context, runtime *app.Runtime, f memoryFlags) (app.MemoryOwnerRecord, int64, string, error) {
	return memoryReadBindingWith(ctx, runtime.OwnerMemoryRecord, f)
}

// memoryReadBindingWith reads the record through read: a tombstone passes
// OwnerMemoryRecordToRetire so task memory whose task is gone is found.
func memoryReadBindingWith(ctx context.Context, read func(context.Context, string) (app.MemoryOwnerRecord, error), f memoryFlags) (app.MemoryOwnerRecord, int64, string, error) {
	revText, hasRev := f.values["revision"]
	digest, hasDigest := f.values["digest"]
	if hasRev != hasDigest {
		return app.MemoryOwnerRecord{}, 0, "", fmt.Errorf("%w: give --revision and --digest together, or neither to use the current record", model.ErrInvalid)
	}
	current, err := read(ctx, f.id)
	if err != nil {
		return app.MemoryOwnerRecord{}, 0, "", err
	}
	if !hasRev {
		return current, current.Revision, current.ContentDigest, nil
	}
	rev, err := strconv.ParseInt(revText, 10, 64)
	if err != nil || rev < 0 {
		return app.MemoryOwnerRecord{}, 0, "", fmt.Errorf("%w: --revision must be a non-negative number", model.ErrInvalid)
	}
	return current, rev, strings.TrimSpace(digest), nil
}

func memoryEnvelope(runtime *app.Runtime, id string, revision int64) (app.CommandEnvelope, error) {
	key, err := memoryIdempotencyKey()
	if err != nil {
		return app.CommandEnvelope{}, err
	}
	return app.CommandEnvelope{ProjectID: runtime.ProjectIdentity(), SessionID: "cli", TargetID: id, ExpectedVersion: revision, IdempotencyKey: key}, nil
}

func memoryResultLine(res app.MemoryOwnerResult, success string) string {
	if res.Notice != "" {
		return success + "\n" + res.Notice
	}
	return success
}

func (c command) memoryConfirm(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"category", "rationale", "revision", "digest"}, nil)
	if err != nil {
		return err
	}
	if f.id == "" {
		return fmt.Errorf("%w: memory confirm requires a memory ID", model.ErrInvalid)
	}
	category, err := f.category()
	if err != nil {
		return err
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	_, rev, digest, err := memoryReadBinding(octx, runtime, f)
	if err != nil {
		return err
	}
	e, err := memoryEnvelope(runtime, f.id, rev)
	if err != nil {
		return err
	}
	res, err := runtime.CommandConfirmMemory(octx, e, app.MemoryConfirmRequest{MemoryID: f.id, ExpectedRevision: rev, ExpectedDigest: digest, Category: category, Rationale: f.values["rationale"]})
	if err != nil {
		return err
	}
	line := "Confirmed " + res.ID + " as owner memory."
	if res.AlreadyDone {
		line = res.ID + " is already owner memory."
	}
	return c.print(res, memoryResultLine(res, line))
}

func (c command) memoryEdit(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"body", "body-file", "title", "category", "rationale", "revision", "digest"}, nil)
	if err != nil {
		return err
	}
	if f.id == "" {
		return fmt.Errorf("%w: memory edit requires a memory ID", model.ErrInvalid)
	}
	body, hasBody := f.values["body"]
	path, hasFile := f.values["body-file"]
	if hasBody == hasFile {
		return fmt.Errorf("%w: memory edit requires exactly one of --body=TEXT or --body-file=PATH", model.ErrInvalid)
	}
	category, err := f.category()
	if err != nil {
		return err
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	if hasFile {
		if body, err = runtime.ReadOwnerMemoryBodyFile(octx, path); err != nil {
			return err
		}
	}
	current, rev, digest, err := memoryReadBinding(octx, runtime, f)
	if err != nil {
		return err
	}
	title, hasTitle := f.values["title"]
	if !hasTitle {
		title = current.Title
	}
	e, err := memoryEnvelope(runtime, f.id, rev)
	if err != nil {
		return err
	}
	res, err := runtime.CommandEditMemory(octx, e, app.MemoryEditRequest{MemoryID: f.id, ExpectedRevision: rev, ExpectedDigest: digest, Title: title, Body: body, Category: category, Rationale: f.values["rationale"]})
	if err != nil {
		return err
	}
	return c.print(res, memoryResultLine(res, "Saved "+res.ID+" as owner memory; it supersedes "+res.PreviousID+"."))
}

func (c command) memoryReject(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"reason", "revision", "digest"}, nil)
	if err != nil {
		return err
	}
	if f.id == "" {
		return fmt.Errorf("%w: memory reject requires a memory ID", model.ErrInvalid)
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	_, rev, digest, err := memoryReadBinding(octx, runtime, f)
	if err != nil {
		return err
	}
	e, err := memoryEnvelope(runtime, f.id, rev)
	if err != nil {
		return err
	}
	res, err := runtime.CommandRejectMemory(octx, e, app.MemoryDecisionRequest{MemoryID: f.id, ExpectedRevision: rev, ExpectedDigest: digest, Reason: f.values["reason"]})
	if err != nil {
		return err
	}
	return c.print(res, memoryResultLine(res, "Rejected "+res.ID+"."))
}

func (c command) memoryTombstone(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"reason", "revision", "digest"}, []string{"dry-run"})
	if err != nil {
		return err
	}
	if f.id == "" {
		return fmt.Errorf("%w: memory tombstone requires a memory ID", model.ErrInvalid)
	}
	if f.switches["dry-run"] {
		return c.print(map[string]any{"action": "memory.tombstone", "memory_id": f.id, "dry_run": true, "status": "DRY_RUN"}, fmt.Sprintf("tombstone dry-run memory_id=%s", f.id))
	}
	reason, ok := f.values["reason"]
	if !ok || strings.TrimSpace(reason) == "" {
		reason = "operator tombstone via CLI"
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	_, rev, digest, err := memoryReadBindingWith(octx, runtime.OwnerMemoryRecordToRetire, f)
	if err != nil {
		return err
	}
	e, err := memoryEnvelope(runtime, f.id, rev)
	if err != nil {
		return err
	}
	res, err := runtime.CommandTombstoneMemory(octx, e, app.MemoryDecisionRequest{MemoryID: f.id, ExpectedRevision: rev, ExpectedDigest: digest, Reason: reason})
	if err != nil {
		return err
	}
	out := map[string]any{"action": "memory.tombstone", "memory_id": res.ID, "status": "TOMBSTONED_OK", "revision": res.Revision, "contract_stale": res.ContractStale, "rebind_required": res.RebindRequired}
	if res.Notice != "" {
		out["notice"] = res.Notice
	}
	return c.print(out, memoryResultLine(res, fmt.Sprintf("tombstoned memory_id=%s revision=%d", res.ID, res.Revision)))
}

const memoryListMaximum = 500

func (c command) memoryList(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"category", "view"}, []string{"include-sessions", "include-tombstoned"})
	if err != nil {
		return err
	}
	if f.id != "" {
		return fmt.Errorf("%w: memory list takes no ID", model.ErrInvalid)
	}
	category, err := f.category()
	if err != nil {
		return err
	}
	view := app.MemoryOwnerView(f.values["view"])
	if view == "" && f.switches["include-tombstoned"] {
		view = app.MemoryOwnerViewAll
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	q := app.MemoryOwnerQuery{View: view, Category: category, IncludeSessions: f.switches["include-sessions"], Limit: 50}
	entries := []app.MemoryOwnerEntry{}
	var counts app.MemoryStatusReport
	for len(entries) < memoryListMaximum {
		page, err := runtime.OwnerMemoryList(octx, q)
		if err != nil {
			return err
		}
		counts = page.Counts
		for _, entry := range page.Entries {
			// The all view keeps rejected and superseded history; tombstones
			// show only when asked for.
			if entry.Lifecycle == string(model.MemoryTombstoned) && !f.switches["include-tombstoned"] {
				continue
			}
			entries = append(entries, entry)
		}
		if page.Next == "" {
			break
		}
		q.After = page.Next
	}
	if len(entries) > memoryListMaximum {
		entries = entries[:memoryListMaximum]
	}
	human := fmt.Sprintf("memory list count=%d", len(entries))
	for _, e := range entries {
		human += fmt.Sprintf("\n%s %s %s %s %s", e.ID, e.Lifecycle, e.Authority, e.Category, e.Title)
	}
	return c.print(map[string]any{"items": entries, "counts": counts}, human)
}

func (c command) memoryReviewLegacy(ctx context.Context, runtime *app.Runtime, args []string) error {
	f, err := parseMemoryFlags(args, []string{"category", "limit"}, []string{"confirm"})
	if err != nil {
		return err
	}
	if f.id != "" {
		return fmt.Errorf("%w: memory review-legacy takes no ID", model.ErrInvalid)
	}
	category, err := f.category()
	if err != nil {
		return err
	}
	limit := memoryListMaximum
	if raw, ok := f.values["limit"]; ok {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 || limit > memoryListMaximum {
			return fmt.Errorf("%w: --limit must be 1..%d", model.ErrInvalid, memoryListMaximum)
		}
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	entries, report, err := runtime.OwnerMemoryLegacy(octx, category, limit)
	if err != nil {
		return err
	}
	byCategory := map[model.MemoryCategory][]app.MemoryOwnerEntry{}
	addBytes := 0
	for _, e := range entries {
		byCategory[e.Category] = append(byCategory[e.Category], e)
		addBytes += len(e.Title) + e.BodyBytes
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Memories the Marshal saved that wait for your confirmation: %d", len(entries))
	groups := map[string]int{}
	for _, cat := range model.MemoryCategories() {
		list := byCategory[cat]
		if len(list) == 0 {
			continue
		}
		groups[string(cat)] = len(list)
		fmt.Fprintf(&b, "\n%s (%d)", cat, len(list))
		for _, e := range list {
			fmt.Fprintf(&b, "\n  %s r%d %s", e.ID, e.Revision, e.Title)
		}
	}
	projectedRecords := report.Mandatory.Records + len(entries)
	projectedBytes := report.Mandatory.Bytes + addBytes
	projection := fmt.Sprintf("Confirming all would make owner memory %d of %d records and %d of %d bytes.", projectedRecords, report.Mandatory.RecordCap, projectedBytes, report.Mandatory.ByteCap)
	out := map[string]any{"items": entries, "by_category": groups, "mandatory": report.Mandatory, "projected_records": projectedRecords, "projected_bytes": projectedBytes}
	if !f.switches["confirm"] {
		b.WriteString("\n" + projection)
		if len(entries) > 0 {
			b.WriteString("\nConfirm them with --confirm, or one at a time with marshal memory confirm MEM-ID.")
		}
		return c.print(out, b.String())
	}
	if projectedRecords > report.Mandatory.RecordCap || projectedBytes > report.Mandatory.ByteCap {
		return fmt.Errorf("%w: %s One plan cannot carry that; confirm fewer (--category or --limit) or tombstone old entries first. Nothing was confirmed", model.ErrInvalid, projection)
	}
	b.WriteString("\n" + projection)
	confirmed, skipped, stale := 0, 0, 0
	var stopped error
	for _, e := range entries {
		env, err := memoryEnvelope(runtime, e.ID, e.Revision)
		if err != nil {
			return err
		}
		_, err = runtime.CommandConfirmMemory(octx, env, app.MemoryConfirmRequest{MemoryID: e.ID, ExpectedRevision: e.Revision, ExpectedDigest: e.ContentDigest})
		switch {
		case err == nil:
			confirmed++
		case errors.Is(err, model.ErrConflict):
			stale++
		default:
			if _, isLimit := model.LimitOf(err); isLimit {
				stopped = err
			} else {
				skipped++
			}
		}
		if stopped != nil {
			break
		}
	}
	fmt.Fprintf(&b, "\nconfirmed=%d skipped=%d stale=%d", confirmed, skipped, stale)
	if stopped != nil {
		b.WriteString("\nStopped: " + stopped.Error())
		out["stopped"] = stopped.Error()
	}
	if confirmed > 0 {
		b.WriteString("\n" + app.MemoryNoticeContractStale)
		out["notice"] = app.MemoryNoticeContractStale
	}
	out["confirmed"], out["skipped"], out["stale"] = confirmed, skipped, stale
	return c.print(out, b.String())
}
