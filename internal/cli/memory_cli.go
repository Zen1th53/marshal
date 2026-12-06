package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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
			human += fmt.Sprintf("\n%s %s %s", memoryTerminalLine(item.ID), item.Lifecycle, memoryTerminalLine(item.Title))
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
		return c.print(rec, fmt.Sprintf("%s %s %s", memoryTerminalLine(rec.ID), rec.Lifecycle, memoryTerminalLine(rec.Title)))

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
			human += fmt.Sprintf("\n%s %s %s", memoryTerminalLine(r.ID), r.Lifecycle, memoryTerminalLine(r.Title))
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
		// Promote makes operator authority, as confirm does, so it is a
		// confirm: the same gate and the same checks (owner visibility, task,
		// private and restricted memory, session history, the size one plan
		// carries), the same contract notice and the same audit event.
		octx, err := memoryOwnerControl(ctx, runtime)
		if err != nil {
			return err
		}
		existing, err := runtime.OwnerMemoryRecord(octx, memID)
		if err != nil {
			return err
		}
		if err := c.memoryOwnerConsent(memoryGateMake("promote", "promote"), memoryConsentToken(memID), []memoryOwnerShown{{memID, existing.Title, existing.Body}}); err != nil {
			return err
		}
		// Promote keeps what it applies to; confirm covers saved memory.
		if existing.Lifecycle != string(model.MemoryCandidate) && existing.Lifecycle != string(model.MemoryVerified) {
			return fmt.Errorf("%w: only candidate or verified memory can be promoted; confirm %s with marshal memory confirm", model.ErrConflict, memID)
		}
		e, err := memoryEnvelope(runtime, memID, existing.Revision)
		if err != nil {
			return err
		}
		res, err := runtime.CommandConfirmMemory(octx, e, app.MemoryConfirmRequest{MemoryID: memID, ExpectedRevision: existing.Revision, ExpectedDigest: existing.ContentDigest})
		if err != nil {
			return err
		}
		out := map[string]any{"action": "memory.promote", "memory_id": memID, "status": "PROMOTED_OK", "revision": res.Revision, "contract_stale": res.ContractStale}
		if res.Notice != "" {
			out["notice"] = res.Notice
		}
		return c.print(out, memoryResultLine(res, fmt.Sprintf("promoted memory_id=%s revision=%d", memID, res.Revision)))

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
			human += fmt.Sprintf("\n%s %s digest=%s", memoryTerminalLine(r.ID), r.Lifecycle, memoryTerminalLine(r.ContentDigest))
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

// memoryOwnerTerminal reports whether the command runs on an interactive
// terminal. It is the test seam of the terminal gate: only test code replaces
// it, and no flag or environment variable can. A pseudo-terminal that any
// process can allocate counts as a terminal here; see memoryOwnerConsent.
var memoryOwnerTerminal = func(c command) bool { return c.isInteractiveTerminal() }

// memoryGate describes one owner command for the terminal gate: what it does
// to owner memory and where else the owner can do it.
type memoryGate struct {
	command   string // the command a refusal names: confirm, edit, promote, review-legacy --confirm, tombstone
	action    string // the verb the prompt asks for: confirm, save, promote, tombstone
	effect    string // "makes owner memory" or "retires owner memory"
	warning   string // printed before the prompt
	elsewhere string // where else the owner can do it
}

// memoryGateMake is the gate of a command that makes owner memory by
// confirming it: command is what a refusal names, action the prompt's verb.
func memoryGateMake(command, action string) memoryGate {
	return memoryGate{command: command, action: action, effect: "makes owner memory", warning: "This becomes owner memory that the project contract can require.",
		elsewhere: "Confirm it on the Web Board Memory tab or in the Board's Memory view instead"}
}

// memoryGateEdit is the gate of memory edit: the saved edit is owner memory.
var memoryGateEdit = memoryGate{command: "edit", action: "save", effect: "makes owner memory", warning: "This becomes owner memory that the project contract can require.",
	elsewhere: "Edit it on the Web Board Memory tab instead"}

// memoryGateRetire is the gate of a tombstone of owner memory. The terminal
// Board cannot tombstone, so the refusal names the Web Board only.
var memoryGateRetire = memoryGate{command: "tombstone", action: "tombstone", effect: "retires owner memory", warning: "This retires owner memory: workers and briefings stop receiving it, and a project contract that requires it must be accepted again.",
	elsewhere: "Tombstone it on the Web Board Memory tab instead"}

// memoryRetireNeedsOwner reports whether a tombstone of rec retires owner
// memory: an owner-confirmed record, or one the accepted contract requires.
// Agent memory binds nothing, so its tombstone stays ungated, as does reject,
// which applies only to candidates (see memoryReject).
func memoryRetireNeedsOwner(rec app.MemoryOwnerRecord) bool {
	if rec.Mandatory {
		return true
	}
	switch model.MemoryAuthority(rec.Authority) {
	case model.AuthorityOperator, model.AuthorityPolicy:
		return true
	}
	return false
}

// memoryOwnerShown is one record an owner gate prints whole.
type memoryOwnerShown struct{ id, title, body string }

// memoryTerminalText keeps agent-written text from steering the terminal:
// control characters other than newline and tab are dropped, and so are
// format characters (bidi overrides, zero-width characters) that would
// reorder or hide what is shown.
func memoryTerminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == 0x7f || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// memoryTerminalLine is memoryTerminalText for one row of human output:
// agent-written text cannot start a row of its own, move the cursor or
// reorder the line, so line breaks become spaces and control and format
// characters (bidi overrides among them) are dropped.
func memoryTerminalLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || r == 0x7f || unicode.Is(unicode.Cf, r) || r == utf8.RuneError:
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// memoryConsentToken is what the owner types to confirm one record: the
// last six characters of its ID.
func memoryConsentToken(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[len(id)-6:]
}

// memoryOwnerConsent is the terminal gate of every CLI command that makes
// owner memory (confirm, edit, promote, review-legacy --confirm) or retires it
// (tombstone of owner-confirmed or contract-required memory). The command must
// run on an interactive terminal, print the whole text and get token typed
// back.
//
// This is a speed bump against careless and protocol-driven use, such as an
// agent running the command from a tool call that has no terminal. It is not a
// security boundary: any process running as the owner's OS user can allocate a
// pseudo-terminal, read the token from the prompt and type it, and could just
// as well write the owner-only state database directly. The Board and the Web
// Board session are owner surfaces only in the same sense: they prove the OS
// user, not that a human pressed the key. The real boundary is the OS account.
func (c command) memoryOwnerConsent(g memoryGate, token string, shown []memoryOwnerShown) error {
	if !memoryOwnerTerminal(c) {
		return fmt.Errorf("%w: marshal memory %s %s, so it runs only at an interactive terminal, where it shows the whole text and asks for part of the ID to be typed. %s. Nothing was changed", model.ErrPolicyDenied, g.command, g.effect, g.elsewhere)
	}
	out := c.stderr
	if out == nil {
		out = c.stdout
	}
	// The ID and title are one line each, so agent-written text cannot open
	// a line of its own beside them; the body keeps its line breaks.
	for _, s := range shown {
		fmt.Fprintf(out, "\n%s\ntitle: %s\n%s\n", memoryTerminalLine(s.id), memoryTerminalLine(s.title), memoryTerminalText(s.body))
	}
	fmt.Fprintf(out, "\n%s Type %s to %s it, anything else cancels: ", g.warning, token, g.action)
	line, err := bufio.NewReader(c.stdin).ReadString('\n')
	if err != nil && line == "" {
		return fmt.Errorf("%w: no confirmation was typed; nothing was changed", model.ErrPolicyDenied)
	}
	if strings.TrimSpace(line) != token {
		return fmt.Errorf("%w: the typed text did not match %s; nothing was changed", model.ErrPolicyDenied, token)
	}
	return nil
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
	current, rev, digest, err := memoryReadBinding(octx, runtime, f)
	if err != nil {
		return err
	}
	if current.Revision != rev || current.ContentDigest != digest {
		return fmt.Errorf("%w: %s changed since it was read (revision %d, read %d); nothing was confirmed", model.ErrConflict, f.id, current.Revision, rev)
	}
	if err := c.memoryOwnerConsent(memoryGateMake("confirm", "confirm"), memoryConsentToken(f.id), []memoryOwnerShown{{f.id, current.Title, current.Body}}); err != nil {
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
	if current.Revision != rev || current.ContentDigest != digest {
		return fmt.Errorf("%w: %s changed since it was read (revision %d, read %d); nothing was saved", model.ErrConflict, f.id, current.Revision, rev)
	}
	if err := c.memoryOwnerConsent(memoryGateEdit, memoryConsentToken(f.id), []memoryOwnerShown{{f.id + " as you edited it", title, body}}); err != nil {
		return err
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

// memoryReject has no terminal gate: reject applies only to candidates, and a
// candidate is never owner memory (that is a durable or verified record) and
// binds nothing, so a reject never removes what binds workers.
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
	// The reason is required, as on the Web Board: it is kept with the record.
	reason := strings.TrimSpace(f.values["reason"])
	if reason == "" {
		return fmt.Errorf("%w: memory tombstone requires --reason=TEXT: say why %s is retired", model.ErrInvalid, f.id)
	}
	octx, err := memoryOwnerControl(ctx, runtime)
	if err != nil {
		return err
	}
	current, rev, digest, err := memoryReadBindingWith(octx, runtime.OwnerMemoryRecordToRetire, f)
	if err != nil {
		return err
	}
	// The same checks the tombstone makes, without the change. The dry run
	// reports a changed record first; both paths refuse a record that cannot
	// be tombstoned before the owner is asked to type anything.
	if f.switches["dry-run"] && (current.Revision != rev || current.ContentDigest != digest) {
		return fmt.Errorf("%w: %s changed since it was read (revision %d, read %d)", model.ErrConflict, f.id, current.Revision, rev)
	}
	if !slices.Contains(current.Actions, "tombstone") {
		return fmt.Errorf("%w: %s is %s; only a saved memory you may retire can be tombstoned", model.ErrInvalid, f.id, current.Lifecycle)
	}
	if f.switches["dry-run"] {
		return c.print(map[string]any{"action": "memory.tombstone", "memory_id": f.id, "dry_run": true, "status": "DRY_RUN", "revision": current.Revision, "lifecycle": current.Lifecycle}, fmt.Sprintf("tombstone dry-run memory_id=%s revision=%d lifecycle=%s: would be tombstoned", f.id, current.Revision, current.Lifecycle))
	}
	// Retiring owner memory gets the same terminal gate as making it; the dry
	// run above changes nothing and stays open.
	if memoryRetireNeedsOwner(current) {
		if err := c.memoryOwnerConsent(memoryGateRetire, memoryConsentToken(f.id), []memoryOwnerShown{{f.id, current.Title, current.Body}}); err != nil {
			return err
		}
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
		human += fmt.Sprintf("\n%s %s %s %s %s", memoryTerminalLine(e.ID), memoryTerminalLine(e.Lifecycle), memoryTerminalLine(e.Authority), memoryTerminalLine(string(e.Category)), memoryTerminalLine(e.Title))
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
			fmt.Fprintf(&b, "\n  %s r%d %s", memoryTerminalLine(e.ID), e.Revision, memoryTerminalLine(e.Title))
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
	// The list carries only snippets: each record is read whole, shown, and
	// confirmed at the revision and digest shown.
	shown := make([]memoryOwnerShown, 0, len(entries))
	for i, e := range entries {
		whole, err := runtime.OwnerMemoryRecord(octx, e.ID)
		if err != nil {
			return err
		}
		entries[i].Revision, entries[i].ContentDigest = whole.Revision, whole.ContentDigest
		shown = append(shown, memoryOwnerShown{whole.ID, whole.Title, whole.Body})
	}
	if len(entries) > 0 {
		if err := c.memoryOwnerConsent(memoryGateMake("review-legacy --confirm", "confirm"), fmt.Sprintf("confirm %d", len(entries)), shown); err != nil {
			return err
		}
	}
	b.WriteString("\n" + projection)
	confirmed, skipped, stale, notBinding := 0, 0, 0, 0
	// The contract notice is said once for the batch, and only when a
	// confirm made an accepted contract out of date.
	contractStale, activeRun := false, false
	var stopped error
	for _, e := range entries {
		env, err := memoryEnvelope(runtime, e.ID, e.Revision)
		if err != nil {
			return err
		}
		res, err := runtime.CommandConfirmMemory(octx, env, app.MemoryConfirmRequest{MemoryID: e.ID, ExpectedRevision: e.Revision, ExpectedDigest: e.ContentDigest})
		switch {
		case err == nil:
			confirmed++
			if !app.MemoryCategoryBindsWorkers(res.Category) {
				notBinding++
			}
			if res.ContractStale {
				contractStale = true
				activeRun = activeRun || strings.Contains(res.Notice, app.MemoryNoticeActiveRun)
			}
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
	if contractStale {
		notice := app.MemoryNoticeContractStale
		if activeRun {
			notice += " " + app.MemoryNoticeActiveRun
		}
		b.WriteString("\n" + notice)
		out["notice"] = notice
	}
	if notBinding > 0 {
		// Said once for the batch, not once per record.
		line := fmt.Sprintf(app.MemoryNoticeNotBindingBulkFormat, notBinding)
		b.WriteString("\n" + line)
		out["not_binding_notice"] = line
	}
	out["confirmed"], out["skipped"], out["stale"] = confirmed, skipped, stale
	return c.print(out, b.String())
}
