package architecturereview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

type Config struct {
	Context                           context.Context
	Project, ArchitectureID, StateDir string
	Proposal                          json.RawMessage
	Layouts                           map[string]Layout
	Language                          string
	UI                                json.RawMessage
	Localize                          func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	AllowUntranslatedUI               bool
	Feedback                          func(context.Context, json.RawMessage) (json.RawMessage, error)
	Manual                            func() bool // in the default edition, open feedback never prevents accepting in Manual mode
	AutoDeliveryBranch                string
	OnApprove                         func(json.RawMessage) error
	Builders                          func(context.Context) []BuilderOption
	BuilderLimits                     func() map[string]string
	// AcceptBlocked, when it returns a non-empty reason, is shown on the page
	// and refuses Accept. OnAccepted runs after an acceptance was saved.
	AcceptBlocked func() string
	// Withdrawn, when it returns a non-empty note for the project contract
	// the page was built from (id, revision, digest), says the page's
	// revision was withdrawn: the page shows the note instead of Accept,
	// and Accept is refused with it.
	Withdrawn      func(id string, revision int64, digest string) string
	OnAccepted     func(json.RawMessage)
	OnAcceptedFrom func(json.RawMessage, AcceptSource)
	OnChange       func()
	// Design reads the design review of the current goal (nil = none). Its
	// result is untrusted model-written memory and is normalised strictly.
	Design func(context.Context) (json.RawMessage, error)
	// InitialRevision preserves the browser draft sequence when replacing a contract view.
	InitialRevision int64
	// ReadOnly opens the accepted project without manufacturing a new approval.
	ReadOnly     bool
	InspectSaved bool // use the exact persisted accepted state without writes
	History      func(context.Context, int64) (json.RawMessage, error)
	Conformance  func(context.Context) (json.RawMessage, error)
	// WorkspaceEvidence reads current observations for the diagram's topology.
	WorkspaceEvidence func(context.Context, projectcontext.Contract) ([]architectureworkspace.Finding, architectureworkspace.Records, string)
	// KnownSecrets supplies the host workspace secrets for display redaction.
	KnownSecrets func() []string
	// CodeRoot, when set, is the absolute project root the browser's
	// Advanced view reads to derive a read-only code level for a part that
	// declares no sub-parts. Derived levels are never stored or accepted.
	CodeRoot string
	// FrameAncestors lists the origins that may show the review page in a
	// frame (the owner's Web Board). nil or empty: no page may.
	FrameAncestors func() []string
}

// BuilderOption is one provider the owner may pick for a part, as the
// browser shows it. Limit and Reason are plain English.
type BuilderOption struct {
	ID, Glyph     string
	Available     bool
	Limit, Reason string
}

type Review struct {
	mu           sync.Mutex
	config       Config
	state        map[string]any
	layouts      map[string]Layout
	layoutDigest string
	writeFile    func(string, any) error
	work         sync.WaitGroup
	requests     map[string]context.CancelFunc
	optionsAt    time.Time
	options      []BuilderOption
	changes      map[string]any
	designAt     time.Time
	designValue  map[string]any
	designDigest string
	codeViews    map[string]codeViewEntry
}

type codeViewEntry struct {
	at   time.Time
	view *CodeView
}

// Wait blocks until every background feedback worker has finished and written
// its final state. Callers cancel Config.Context first; submissions made after
// that are refused, so Wait cannot race a new worker. It briefly takes the
// review lock so a submission that passed the context check has registered.
func (r *Review) Wait() {
	r.mu.Lock()
	r.mu.Unlock()
	r.work.Wait()
}

func New(config Config) (*Review, error) {
	if config.Context == nil {
		config.Context = context.Background()
	}
	if strings.TrimSpace(config.Project) == "" || strings.TrimSpace(config.ArchitectureID) == "" || !filepath.IsAbs(config.StateDir) {
		return nil, errors.New("canonical project, architecture ID and absolute state directory are required")
	}
	if err := ensurePrivateDirectory(config.StateDir); err != nil {
		return nil, err
	}
	r := &Review{config: config, writeFile: writePrivate}
	file := filepath.Join(config.StateDir, "state.json")
	raw, err := readPrivate(file)
	if err == nil {
		r.state, err = decodeObject(raw)
		if err != nil {
			return nil, err
		}
		if r.state["protocol_version"] != Version || r.state["project"] != config.Project || r.state["architecture_id"] != config.ArchitectureID {
			return nil, errors.New("stored review belongs to a different project or protocol")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else {
		architecture, err := decodeObject(config.Proposal)
		if err != nil {
			return nil, err
		}
		if err = validateArchitecture(architecture); err != nil {
			return nil, err
		}
		revision := config.InitialRevision
		if source, ok := architecture["source_contract"].(map[string]any); ok {
			if n, valid := integer(source["revision"]); valid && n > revision {
				revision = n
			}
		}
		if revision < 1 {
			revision = 1
		}
		r.state = map[string]any{"protocol_version": Version, "project": config.Project, "architecture_id": config.ArchitectureID, "revision": json.Number(fmt.Sprint(revision)), "architecture": architecture, "comments": []any{}, "approved": false, "builders": map[string]any{}}
	}
	architecture, ok := r.state["architecture"].(map[string]any)
	if !ok {
		return nil, errors.New("stored architecture is invalid")
	}
	if err = validateArchitecture(architecture); err != nil {
		return nil, err
	}
	if revision, ok := integer(r.state["revision"]); !ok || revision < 1 {
		return nil, errors.New("stored architecture revision is invalid")
	}
	if _, exists := r.state["builders"]; !exists {
		r.state["builders"] = map[string]any{}
	} else {
		builders, ok := r.state["builders"].(map[string]any)
		if !ok {
			return nil, errors.New("stored architecture builders are invalid")
		}
		if err = architecturecodec.ValidateBuilders(builders, architecture); err != nil {
			return nil, err
		}
	}
	var storedLayouts json.RawMessage
	if len(config.Layouts) == 0 {
		if stored, exists := r.state["layout_file"]; exists {
			name, valid := stored.(string)
			if !valid || !strings.HasSuffix(name, ".json") || !digestPattern.MatchString(strings.TrimSuffix(name, ".json")) {
				return nil, errors.New("stored drawing reference is invalid")
			}
			data, readErr := readPrivate(filepath.Join(config.StateDir, "layouts", name))
			if readErr != nil {
				return nil, fmt.Errorf("stored drawing geometry: %w", readErr)
			}
			storedLayouts = data
		} else {
			if _, exists := r.state["layout_digest"]; exists {
				return nil, errors.New("stored exact drawing geometry is missing")
			}
			raw, _ := canonicalJSON(architecture)
			config.Layouts, err = GenericLayouts(raw)
			if err != nil {
				return nil, err
			}
		}
	}
	layoutRaw := storedLayouts
	if layoutRaw == nil {
		layoutRaw, err = json.Marshal(config.Layouts)
		if err != nil {
			return nil, err
		}
	}
	architectureRaw, err := canonicalJSON(architecture)
	if err != nil {
		return nil, err
	}
	config.Layouts, r.layouts, r.layoutDigest, err = BindStoredLayouts(architectureRaw, layoutRaw)
	if err != nil {
		return nil, err
	}
	layoutFile := r.layoutDigest + ".json"
	if previous, exists := r.state["layout_file"]; exists && storedLayouts != nil && previous != layoutFile {
		return nil, errors.New("persisted drawing geometry differs from its content binding")
	}
	// A stored accepted review opened for inspection uses its saved language
	// and geometry without rewriting either file.
	if config.InspectSaved {
		if !config.ReadOnly || storedLayouts == nil || r.state["approved"] != true {
			return nil, errors.New("inspection requires a saved accepted architecture")
		}
		data, err := canonicalJSON(r.state)
		if err != nil {
			return nil, err
		}
		packet, err := ValidateStoredState(data, config.Project)
		if err != nil {
			return nil, err
		}
		var saved struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(packet, &saved); err != nil || saved.Status != "accepted" {
			return nil, errors.New("stored read-only architecture has no valid acceptance")
		}
		r.config.Language, _ = r.state["language"].(string)
		r.changes, _ = r.revisionChanges()
		return r, nil
	}
	if err = r.writeFile(filepath.Join(config.StateDir, "layouts", layoutFile), config.Layouts); err != nil {
		return nil, err
	}
	currentDigest, err := digestValue(architecture)
	if err != nil {
		return nil, err
	}
	if previous, exists := r.state["digest"]; exists && previous != currentDigest {
		return nil, errors.New("stored architecture digest does not match its content")
	}
	comments, ok := r.state["comments"].([]any)
	if !ok {
		return nil, errors.New("stored feedback history is invalid")
	}
	for _, value := range comments {
		entry, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("invalid stored feedback entry")
		}
		id, ok := entry["id"].(string)
		if !ok || !requestIDPattern.MatchString(id) {
			return nil, errors.New("invalid stored feedback identity")
		}
		if entry["status"] == "queued" || entry["status"] == "running" {
			if entry["resolved"] == true {
				continue
			}
			entry["status"] = "not_answered"
			entry["resolved"] = false
		}
	}
	if previous, exists := r.state["layout_digest"]; exists && previous != r.layoutDigest {
		r.state["approved"] = false
		delete(r.state, "approval")
	}
	r.state["layout_digest"] = r.layoutDigest
	r.state["layout_file"] = layoutFile
	var cached map[string]any
	if ui, exists := r.state["ui"]; exists {
		var valid bool
		cached, valid = ui.(map[string]any)
		if !valid {
			return nil, errors.New("stored UI overlay is invalid")
		}
		storedLanguage, _ := r.state["language"].(string)
		if err = validateNormalizedUI(cached, storedLanguage, architecture); err != nil {
			return nil, err
		}
		storedUIDigest, digestErr := digestValue(cached)
		if digestErr != nil || r.state["ui_digest"] != storedUIDigest || r.state["ui_architecture_digest"] != currentDigest {
			return nil, errors.New("stored UI translation digest is stale")
		}
		if storedLanguage != approvedLanguage(config.Language) {
			cached = nil
		}
	}
	ui, err := r.resolveUI(config.Context, architecture, config.UI, cached)
	if err != nil {
		return nil, err
	}
	oldUIDigest := r.state["ui_digest"]
	if err = bindUI(r.state, ui); err != nil {
		return nil, err
	}
	if oldUIDigest != r.state["ui_digest"] {
		r.state["approved"] = false
		delete(r.state, "approval")
	}
	if approval, _ := r.state["approval"].(map[string]any); r.state["approved"] == true && (approval == nil || approval["source"] != "browser_operator") {
		r.state["approved"] = false
		delete(r.state, "approval")
	}
	if r.state["approved"] == true {
		raw, _ := canonicalJSON(r.state)
		if _, err = ValidateStoredState(raw, config.Project); err != nil {
			return nil, err
		}
	}
	if err = r.commit(r.state); err != nil {
		return nil, err
	}
	// A failure reading the previous snapshot leaves the bar at its first-draft
	// text; it never prevents the review from opening.
	r.changes, _ = r.revisionChanges()
	return r, nil
}

// withdrawnNote is Config.Withdrawn for the contract the page shows; ""
// for a page that names no contract, or one already accepted.
func (r *Review) withdrawnNote() string {
	if r.config.Withdrawn == nil || r.state["approved"] == true {
		return ""
	}
	architecture, _ := r.state["architecture"].(map[string]any)
	source, _ := architecture["source_contract"].(map[string]any)
	if source == nil {
		return ""
	}
	id, _ := source["id"].(string)
	digest, _ := source["digest"].(string)
	revision, _ := integer(source["revision"])
	if id == "" || digest == "" {
		return ""
	}
	return r.config.Withdrawn(id, revision, digest)
}

func (r *Review) State() (json.RawMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.publicState()
}

func (r *Review) manual() bool {
	return marshal.ManualSafeguardsOptional && r.config.Manual != nil && r.config.Manual()
}

const (
	AcceptNextManual = "Accepting records the architecture. Nothing starts by itself: give the next order (tasks, build) when you want it."
	AcceptNextAuto   = "Accept lets the Marshal plan and build; delivery to %s still waits for your Deliver."
)

func (r *Review) publicState() (json.RawMessage, error) {
	state, err := cloneObject(r.state)
	if err != nil {
		return nil, err
	}
	state["layouts"] = r.layouts
	manual := r.manual()
	state["manual"] = manual
	if manual {
		state["accept_next"] = AcceptNextManual
	} else if marshal.ManualSafeguardsOptional {
		branch := r.config.AutoDeliveryBranch
		if branch == "" {
			branch = "your branch"
		}
		state["accept_next"] = fmt.Sprintf(AcceptNextAuto, branch)
	}
	language, _ := state["language"].(string)
	if words, localized := architecturecodec.RequestUIStrings(language); localized {
		state["request_strings"] = words
	}
	if r.config.AllowUntranslatedUI && state["language"] != approvedLanguage(r.config.Language) {
		state["translation_notice"] = "Marshal could not translate this review. You can review it with English controls and the original architecture text."
	}
	if architecture, ok := state["architecture"].(map[string]any); ok {
		if base, present := architecture["base_revision"]; present {
			state["base_revision"] = base
		}
	}
	if r.config.ReadOnly {
		state["read_only"], state["current"] = true, true
		state["accept_blocked"] = "This project architecture is already accepted."
	}
	if r.changes != nil {
		state["changes"] = r.changes
	}
	if r.config.AcceptBlocked != nil {
		if reason := r.config.AcceptBlocked(); reason != "" {
			state["accept_blocked"] = reason
		}
	}
	if note := r.withdrawnNote(); note != "" {
		state["withdrawn"], state["accept_blocked"] = note, note
	}
	return canonicalJSON(state)
}
func (r *Review) commit(next map[string]any) error {
	digest, err := digestValue(next["architecture"])
	if err != nil {
		return err
	}
	next["digest"] = digest
	next["layout_digest"] = r.layoutDigest
	buildersDigest, err := architecturecodec.BuildersDigest(next["builders"].(map[string]any))
	if err != nil {
		return err
	}
	next["builders_digest"] = buildersDigest
	if err = r.writeFile(filepath.Join(r.config.StateDir, "state.json"), next); err != nil {
		return err
	}
	r.state = next
	if r.config.OnChange != nil {
		r.config.OnChange()
	}
	return nil
}

// builderOptions returns the providers the owner may pick for a part, or nil
// when this build has no per-part builder. The callback result is cached for
// 10 seconds. Callers hold r.mu; the callback must not take r.mu.
func (r *Review) builderOptions(ctx context.Context) []BuilderOption {
	if r.config.Builders == nil {
		return nil
	}
	now := time.Now()
	if r.options != nil && now.Sub(r.optionsAt) < 10*time.Second {
		return r.options
	}
	r.options = r.config.Builders(ctx)
	r.optionsAt = now
	return r.options
}

// revisionChanges compares the current architecture with the previous
// revision's snapshot. It returns nil for the first revision or when no
// snapshot exists. Revisions only ever change existing objects.
func (r *Review) revisionChanges() (map[string]any, error) {
	current, _ := integer(r.state["revision"])
	if current <= 1 {
		return nil, nil
	}
	prev := current - 1
	data, err := readPrivate(filepath.Join(r.config.StateDir, "revisions", fmt.Sprintf("%d.json", prev)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	snapshot, err := decodeObject(data)
	if err != nil {
		return nil, err
	}
	previous, ok := snapshot["architecture"].(map[string]any)
	if !ok {
		return nil, errors.New("previous revision architecture is invalid")
	}
	architecture := r.state["architecture"].(map[string]any)
	changes := map[string]any{"since": json.Number(fmt.Sprintf("%d", prev))}
	for _, collection := range []string{"components", "connections"} {
		before := map[string]any{}
		if list, ok := previous[collection].([]any); ok {
			for _, value := range list {
				object := value.(map[string]any)
				before[object["id"].(string)] = object
			}
		}
		ids := []any{}
		for _, value := range architecture[collection].([]any) {
			object := value.(map[string]any)
			id := object["id"].(string)
			if prior, exists := before[id]; !exists || !equalJSON(prior, object) {
				ids = append(ids, id)
			}
		}
		changes[collection] = ids
	}
	return changes, nil
}

// design reads and normalises the current goal's design review, cached for 5
// seconds. The callback result is untrusted memory, so hostile shapes are
// rejected; a callback error serves {"present":false} because the design is
// optional and must never block the architecture. Callers hold r.mu; the
// callback must not take r.mu.
func (r *Review) design(ctx context.Context) (map[string]any, string, error) {
	if r.config.Design == nil {
		return map[string]any{"present": false}, "", nil
	}
	now := time.Now()
	if r.designValue != nil && now.Sub(r.designAt) < 5*time.Second {
		return r.designValue, r.designDigest, nil
	}
	raw, err := r.config.Design(ctx)
	if err != nil {
		output := map[string]any{"present": false}
		r.designValue, r.designDigest, r.designAt = output, "", now
		return output, "", nil
	}
	output, digest, err := normaliseDesign(raw)
	if err != nil {
		return nil, "", err
	}
	r.designValue, r.designDigest, r.designAt = output, digest, now
	return output, digest, nil
}

// designFresh is design read now, past the five-second cache: an Accept
// binds the design as it is, not a copy read before it changed. The caller
// holds r.mu.
func (r *Review) designFresh(ctx context.Context) (map[string]any, string, error) {
	r.designAt = time.Time{}
	return r.design(ctx)
}

// normaliseDesign strictly validates model-written design memory into the
// page's shape. Every text is cut to 20 000 runes; present requires at least
// one finding. The digest is computed over the output for Accept binding.
func normaliseDesign(raw json.RawMessage) (map[string]any, string, error) {
	input, err := decodeObject(raw)
	if err != nil {
		return nil, "", err
	}
	if !onlyKeys(input, "brief", "findings", "resolutions") {
		return nil, "", errors.New("design record is invalid")
	}
	item := func(object map[string]any, withProvider bool) (map[string]any, error) {
		allowed := []string{"text"}
		if withProvider {
			allowed = append(allowed, "provider")
		}
		if !onlyKeys(object, allowed...) {
			return nil, errors.New("design record is invalid")
		}
		out := map[string]any{}
		if withProvider {
			provider, ok := designProvider(object["provider"])
			if !ok {
				return nil, errors.New("design record is invalid")
			}
			out["provider"] = provider
		}
		text, ok := object["text"].(string)
		if !ok {
			return nil, errors.New("design record is invalid")
		}
		cut, shortened := shortenRunes(text, 20000)
		out["text"] = cut
		if shortened {
			out["shortened"] = true
		}
		return out, nil
	}
	var brief map[string]any
	if value, exists := input["brief"]; exists {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, "", errors.New("design record is invalid")
		}
		if brief, err = item(object, true); err != nil {
			return nil, "", err
		}
	}
	collect := func(key string, withProvider bool) ([]any, error) {
		out := []any{}
		value, exists := input[key]
		if !exists {
			return out, nil
		}
		list, ok := value.([]any)
		if !ok {
			return nil, errors.New("design record is invalid")
		}
		for _, element := range list {
			object, ok := element.(map[string]any)
			if !ok {
				return nil, errors.New("design record is invalid")
			}
			entry, err := item(object, withProvider)
			if err != nil {
				return nil, err
			}
			out = append(out, entry)
		}
		return out, nil
	}
	findings, err := collect("findings", true)
	if err != nil {
		return nil, "", err
	}
	resolutions, err := collect("resolutions", false)
	if err != nil {
		return nil, "", err
	}
	if len(findings) == 0 {
		return map[string]any{"present": false}, "", nil
	}
	output := map[string]any{"present": true, "findings": findings, "resolutions": resolutions}
	if brief != nil {
		output["brief"] = brief
	}
	digest, err := digestValue(output)
	if err != nil {
		return nil, "", err
	}
	return output, digest, nil
}

func designProvider(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}
	if text == "" {
		return "", true
	}
	for _, provider := range architecturecodec.BuilderProviders {
		if text == provider {
			return text, true
		}
	}
	return "", false
}

func shortenRunes(text string, limit int) (string, bool) {
	if utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	return string([]rune(text)[:limit]), true
}

// setBuilder records the owner's builder for one component. The caller holds
// r.mu. Choosing a builder never changes the architecture, its digest or its
// revision, and is refused once the architecture is accepted.
func (r *Review) setBuilder(ctx context.Context, next, q map[string]any) (json.RawMessage, error) {
	options := r.builderOptions(ctx)
	if options == nil {
		return nil, errors.New("Choosing a builder is not available in this edition.")
	}
	if next["approved"] == true {
		return nil, errors.New("The architecture is accepted; builders are fixed for this run.")
	}
	componentID, _ := q["component_id"].(string)
	architecture := next["architecture"].(map[string]any)
	known := false
	for _, value := range architecture["components"].([]any) {
		if value.(map[string]any)["id"] == componentID {
			known = true
			break
		}
	}
	if !known {
		return nil, errors.New("That part is no longer in the architecture. Select it again.")
	}
	builder, _ := q["builder"].(string)
	builders := next["builders"].(map[string]any)
	if builder == "auto" {
		delete(builders, componentID)
		if err := r.commit(next); err != nil {
			return nil, err
		}
		return r.publicState()
	}
	var chosen *BuilderOption
	for i := range options {
		if options[i].ID == builder {
			chosen = &options[i]
			break
		}
	}
	if chosen == nil {
		return nil, errors.New("Unknown builder.")
	}
	if !chosen.Available {
		return nil, errors.New(builder + " is unavailable: " + chosen.Reason)
	}
	builders[componentID] = builder
	if err := r.commit(next); err != nil {
		return nil, err
	}
	return r.publicState()
}

// AcceptView is what the review shows at one moment: the revision, its
// digests, language, builders and design the terminal Accept is bound to.
type AcceptView struct {
	revision, digest, uiDigest, language, buildersDigest any
	// designDigest is the design review's digest ("" with none); design
	// errs when the design record could not be read.
	designDigest string
	design       error
}

// ErrChangedSinceShown refuses a terminal Accept whose review changed (a
// revision from answered feedback, a builder chosen in the open page) after
// the owner armed it: the owner accepts what was shown, never something
// unseen, as the page's own Accept is refused in the same case.
var ErrChangedSinceShown = errors.New("the architecture changed; press Enter again to accept what it shows now")

// Shown is what the review shows now, its design included.
func (r *Review) Shown() AcceptView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shownLocked(context.Background())
}

func (r *Review) shownLocked(ctx context.Context) AcceptView {
	v := AcceptView{revision: r.state["revision"], digest: r.state["digest"], uiDigest: r.state["ui_digest"], language: r.state["language"], buildersDigest: r.state["builders_digest"]}
	_, v.designDigest, v.design = r.designFresh(ctx)
	return v
}

func (v AcceptView) same(o AcceptView) bool {
	a, aok := integer(v.revision)
	b, bok := integer(o.revision)
	return aok && bok && a == b && v.digest == o.digest && v.uiDigest == o.uiDigest && v.language == o.language && v.buildersDigest == o.buildersDigest &&
		v.design == nil && o.design == nil && v.designDigest == o.designDigest
}

// AcceptShown accepts the revision shown when the owner armed the action.
// A nil view uses the current revision. A changed view returns ErrChangedSinceShown.
func (r *Review) AcceptShown(ctx context.Context, shown *AcceptView) (json.RawMessage, error) {
	r.mu.Lock()
	now := r.shownLocked(ctx)
	if now.design != nil {
		r.mu.Unlock()
		return nil, now.design
	}
	if shown != nil && !shown.same(now) {
		r.mu.Unlock()
		return nil, ErrChangedSinceShown
	}
	// The design digest sent is the one the owner was shown, so Apply's
	// own check refuses a design that changed since.
	designDigest := now.designDigest
	if shown != nil {
		designDigest = shown.designDigest
	}
	q := map[string]any{"protocol_version": Version, "action": "approve", "revision": now.revision, "digest": now.digest, "ui_digest": now.uiDigest, "language": now.language, "builders_digest": now.buildersDigest, "design_digest": designDigest}
	r.mu.Unlock()
	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	out, err := r.apply(ctx, raw, AcceptSource{Board: true})
	if shown != nil && err != nil && !r.Shown().same(*shown) {
		// It changed between the check and the approve.
		return nil, ErrChangedSinceShown
	}
	return out, err
}

// AcceptSource describes where the owner pressed Accept.
type AcceptSource struct {
	Board     bool
	Chat      bool
	WebOrigin string
}

func (r *Review) Apply(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	return r.apply(ctx, raw, AcceptSource{Chat: true})
}

func (r *Review) apply(ctx context.Context, raw json.RawMessage, source AcceptSource) (json.RawMessage, error) {
	if r.config.ReadOnly {
		return nil, errors.New("This project architecture is already accepted; submit a new revision to change it.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	if q["protocol_version"] != Version || !onlyKeys(q, "protocol_version", "action", "revision", "digest", "ui_digest", "language", "target", "request_type", "comment", "followup_to", "request_id", "reason", "component_id", "builder", "builders_digest", "design_digest", "derived") {
		return nil, errors.New("review protocol or request fields are invalid")
	}
	// A request about a code-derived element is re-derived and bound before
	// the state lock: the code view takes that lock itself.
	var derived map[string]any
	if raw, present := q["derived"]; present {
		if q["action"] != "submit" {
			return nil, errors.New("derived code selection is valid only on a submitted request")
		}
		ask, err := parseDerived(raw)
		if err != nil {
			return nil, err
		}
		if derived, err = r.resolveDerived(ctx, ask); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	revision, valid := integer(q["revision"])
	current, _ := integer(r.state["revision"])
	if !valid || revision != current || q["digest"] != r.state["digest"] || q["ui_digest"] != r.state["ui_digest"] || q["language"] != r.state["language"] {
		return nil, errors.New("architecture revision changed; select the target again")
	}
	action, _ := q["action"].(string)
	if action != "withdraw" && action != "retry" {
		if _, ok := q["request_id"]; ok {
			return nil, errors.New("request ID is server-owned")
		}
		if _, ok := q["reason"]; ok {
			return nil, errors.New("withdrawal fields are not valid here")
		}
	}
	next, err := cloneObject(r.state)
	if err != nil {
		return nil, err
	}
	if action == "builder" {
		return r.setBuilder(ctx, next, q)
	}
	if action == "approve" {
		if q["builders_digest"] != next["builders_digest"] {
			return nil, errors.New("Builders changed. Check them and press Accept again.")
		}
		if note := r.withdrawnNote(); note != "" {
			return nil, errors.New(note)
		}
		if r.config.AcceptBlocked != nil {
			if reason := r.config.AcceptBlocked(); reason != "" {
				return nil, errors.New(reason)
			}
		}
		manual := r.manual()
		for _, value := range next["comments"].([]any) {
			if feedbackBlocksAccept(value.(map[string]any), manual) {
				return nil, r.requestError("accept_open_request")
			}
		}
		_, designDigest, _ := r.designFresh(ctx)
		if sent, _ := q["design_digest"].(string); sent != designDigest {
			return nil, errors.New("The design changed. Check it and press Accept again.")
		}
		next["approved"] = true
		approval := map[string]any{"source": "browser_operator", "revision": next["revision"], "digest": next["digest"], "architecture_id": next["architecture_id"], "view_version": "kiss-v1", "layout_digest": r.layoutDigest, "language": next["language"], "ui_digest": next["ui_digest"], "builders_digest": next["builders_digest"]}
		if manual {
			approval["manual"] = true
		}
		if designDigest != "" {
			approval["design_digest"] = designDigest
		}
		next["approval"] = approval
		if r.config.OnApprove != nil {
			accepted, _ := canonicalJSON(next)
			if err = r.config.OnApprove(accepted); err != nil {
				return nil, err
			}
		}
		if err = r.commit(next); err != nil {
			return nil, err
		}
		if r.config.OnAcceptedFrom != nil {
			accepted, _ := r.publicState()
			r.work.Add(1)
			go func() { defer r.work.Done(); r.config.OnAcceptedFrom(accepted, source) }()
		} else if r.config.OnAccepted != nil {
			accepted, _ := r.publicState()
			r.work.Add(1)
			go func() { defer r.work.Done(); r.config.OnAccepted(accepted) }()
		}
		return r.publicState()
	}
	if action == "withdraw" {
		id, _ := q["request_id"].(string)
		entry := findEntry(next, id)
		if !requestIDPattern.MatchString(id) || !openFeedback(entry) {
			return nil, r.requestError("request_already_closed")
		}
		reason, ok := q["reason"].(string)
		if !ok || strings.TrimSpace(reason) == "" || utf8.RuneCountInString(reason) > 5000 {
			return nil, errors.New("withdrawal reason is invalid")
		}
		for openFeedback(entry) {
			entry["resolved"] = true
			entry["withdrawn"] = true
			entry["closed_reason"] = reason
			entry["closed_by"] = "browser_operator"
			entry["closed_at"] = now()
			parent, _ := entry["followup_to"].(string)
			if parent == "" {
				break
			}
			entry = findEntry(next, parent)
		}
		if err = r.commit(next); err != nil {
			return nil, err
		}
		r.cancelRequest(id)
		return r.publicState()
	}
	if action != "submit" && action != "retry" {
		return nil, errors.New("view mode permits only explicit feedback submission")
	}
	if r.config.Feedback == nil {
		return nil, errors.New("actual Marshal feedback adapter is unavailable")
	}
	if err = r.config.Context.Err(); err != nil {
		return nil, err
	}
	retryID, _ := q["request_id"].(string)
	for _, value := range next["comments"].([]any) {
		entry := value.(map[string]any)
		if activeFeedback(entry) && (action != "retry" || entry["id"] != retryID) {
			return nil, r.requestError("accept_wait_reply")
		}
	}
	if action == "retry" {
		return r.retryRequest(next, retryID)
	}
	comment, ok := q["comment"].(string)
	if !ok || strings.TrimSpace(comment) == "" {
		return nil, errors.New("Write a comment or request first.")
	}
	if n := utf8.RuneCountInString(comment); n > MaxRequestCharacters {
		return nil, fmt.Errorf("Your text is %d characters; the limit is %d. Shorten it by %d characters, then submit again.", n, MaxRequestCharacters, n-MaxRequestCharacters)
	}
	kind, _ := q["request_type"].(string)
	if kind != "comment" && kind != "change" {
		return nil, errors.New("invalid feedback request type")
	}
	unbound, ok := q["target"].(map[string]any)
	if !ok {
		return nil, errors.New("exact feedback target is missing")
	}
	target, err := bindTarget(r.layouts, unbound)
	if err != nil {
		return nil, err
	}
	if derived != nil && (target["kind"] != "component" || target["id"] != derived["part"]) {
		return nil, errors.New("derived code selection must name its enclosing part")
	}
	architecture := next["architecture"].(map[string]any)
	selection := selectionFor(architecture, r.layouts, target)
	prior := []any{}
	followup, hasFollowup := q["followup_to"]
	if hasFollowup {
		id, ok := followup.(string)
		previous := findEntry(next, id)
		if !ok || !requestIDPattern.MatchString(id) || !openFeedback(previous) || activeFeedback(previous) {
			return nil, errors.New("previous feedback is not open for a followup")
		}
		for _, v := range next["comments"].([]any) {
			if child := v.(map[string]any); child["followup_to"] == id && child["superseded_by"] == nil {
				return nil, errors.New("continue the most recent followup; branching is forbidden")
			}
		}
		if !equalJSON(previous["target"], target) || !equalJSON(previous["derived"], derivedValue(derived)) {
			return nil, errors.New("followup must address the exact previous target")
		}
		stored, err := readPrivate(filepath.Join(r.config.StateDir, "requests", id+".json"))
		if err != nil {
			return nil, errors.New("previous exact feedback context is unavailable")
		}
		parent, err := decodeObject(stored)
		if err != nil || !equalJSON(parent["selection"], selection) {
			return nil, errors.New("previous selected content changed; a new review is required")
		}
		seen := map[string]bool{}
		for cursor := previous; cursor != nil; {
			cursorID := cursor["id"].(string)
			if seen[cursorID] {
				return nil, errors.New("cyclic feedback history")
			}
			seen[cursorID] = true
			copy := map[string]any{}
			for _, key := range []string{"id", "revision", "digest", "target", "derived", "request_type", "comment", "status", "reply", "questions", "error"} {
				if value, exists := cursor[key]; exists {
					copy[key] = value
				}
			}
			prior = append(prior, copy)
			ancestor, _ := cursor["followup_to"].(string)
			if ancestor == "" {
				break
			}
			cursor = findEntry(next, ancestor)
		}
	}
	entry := map[string]any{"revision": next["revision"], "digest": next["digest"], "target": target, "request_type": kind, "comment": comment}
	if hasFollowup {
		entry["followup_to"] = followup
	}
	envelope := map[string]any{"protocol_version": Version, "project": next["project"], "architecture_id": next["architecture_id"], "revision": next["revision"], "digest": next["digest"], "architecture": architecture, "selection": selection, "request_type": kind, "request": comment}
	envelope["language"] = next["language"]
	envelope["ui_digest"] = next["ui_digest"]
	envelope["display"] = displayFor(next["ui"].(map[string]any))
	if len(prior) > 0 {
		envelope["prior_requests"] = prior
	}
	if derived != nil {
		entry["derived"] = derived
		envelope["derived"] = derived
	}
	return r.queueRequest(next, entry, envelope, nil)
}

func (r *Review) queueRequest(next, entry, envelope, previous map[string]any) (json.RawMessage, error) {
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(nonce[:])
	entry["id"], entry["status"], entry["resolved"], entry["submitted_at"] = id, "queued", false, now()
	envelope["request_id"] = id
	if previous != nil {
		previous["resolved"], previous["superseded_by"] = true, id
	}
	if err := r.writeFile(filepath.Join(r.config.StateDir, "requests", id+".json"), envelope); err != nil {
		return nil, err
	}
	next["comments"] = append(next["comments"].([]any), entry)
	// A comment never changes the architecture, so it never undoes its
	// acceptance (issue #559); only a change request reopens it.
	if entry["derived"] == nil && entry["request_type"] != "comment" {
		next["approved"] = false
		delete(next, "approval")
	}
	if err := r.commit(next); err != nil {
		return nil, err
	}
	if previous != nil {
		r.cancelRequest(previous["id"].(string))
	}
	ctx, cancel := context.WithTimeout(r.config.Context, 600*time.Second)
	if r.requests == nil {
		r.requests = make(map[string]context.CancelFunc)
	}
	r.requests[id] = cancel
	r.work.Add(1)
	go func() {
		defer r.work.Done()
		defer func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.cancelRequest(id)
		}()
		r.process(ctx, id, envelope)
	}()
	return r.publicState()
}

func (r *Review) process(ctx context.Context, id string, envelope map[string]any) {
	fail := func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		next, cloneErr := cloneObject(r.state)
		if cloneErr != nil {
			return
		}
		entry := findEntry(next, id)
		if !activeFeedback(entry) {
			return
		}
		if errors.Is(err, ErrNotAnswered) {
			entry["status"] = "not_answered"
		} else {
			entry["status"] = "failed"
			entry["error"] = err.Error()
		}
		_ = r.commit(next)
	}
	r.mu.Lock()
	next, err := cloneObject(r.state)
	if err == nil {
		entry := findEntry(next, id)
		if entry == nil {
			err = errors.New("queued request disappeared")
		} else if !activeFeedback(entry) {
			r.mu.Unlock()
			return
		} else {
			entry["status"] = "running"
			err = r.commit(next)
		}
	}
	r.mu.Unlock()
	if err != nil {
		fail(err)
		return
	}
	rawEnvelope, err := canonicalJSON(envelope)
	if err != nil {
		fail(err)
		return
	}
	raw, err := r.config.Feedback(ctx, rawEnvelope)
	if err != nil {
		fail(err)
		return
	}
	if err := ctx.Err(); err != nil {
		fail(err)
		return
	}
	result, err := decodeObject(raw)
	if err != nil {
		fail(err)
		return
	}
	if err = checkResult(envelope, result, r.layouts); err != nil {
		fail(err)
		return
	}
	if !equalJSON(envelope["architecture"], result["architecture"]) {
		ui, localizeErr := r.resolveUI(ctx, result["architecture"].(map[string]any), nil, nil)
		if localizeErr != nil {
			fail(localizeErr)
			return
		}
		result["display_overlay"] = ui
	}
	r.mu.Lock()
	err = r.applyResult(id, envelope, result)
	r.mu.Unlock()
	if err != nil {
		fail(err)
	}
}

func (r *Review) applyResult(id string, envelope, result map[string]any) error {
	if !activeFeedback(findEntry(r.state, id)) {
		return nil
	}
	if !equalJSON(r.state["revision"], envelope["revision"]) || r.state["digest"] != envelope["digest"] || r.state["ui_digest"] != envelope["ui_digest"] || r.state["language"] != envelope["language"] {
		return errors.New("Marshal response belongs to a stale architecture revision")
	}
	changed := !equalJSON(r.state["architecture"], result["architecture"])
	if changed && r.state["approved"] == true {
		return errors.New("Marshal response would change an already accepted architecture revision")
	}
	if err := r.writeFile(filepath.Join(r.config.StateDir, "results", id+".json"), result); err != nil {
		return err
	}
	next, err := cloneObject(r.state)
	if err != nil {
		return err
	}
	if changed {
		// Preserve unresolved selections outside this request's explicit lineage.
		lineage := map[string]bool{id: true}
		if prior, ok := envelope["prior_requests"].([]any); ok {
			for _, v := range prior {
				lineage[v.(map[string]any)["id"].(string)] = true
			}
		}
		proposed := result["architecture"].(map[string]any)
		current := next["architecture"].(map[string]any)
		for _, value := range next["comments"].([]any) {
			entry := value.(map[string]any)
			if entry["resolved"] == true || lineage[entry["id"].(string)] || entry["derived"] != nil {
				continue
			}
			target, ok := entry["target"].(map[string]any)
			if !ok {
				return errors.New("unresolved feedback target is invalid")
			}
			if !equalJSON(selectionFor(current, r.layouts, target), selectionFor(proposed, r.layouts, target)) {
				return errors.New("change would orphan unresolved feedback; answer or withdraw it first")
			}
		}
		revision, _ := integer(next["revision"])
		if err = r.writeFile(filepath.Join(r.config.StateDir, "revisions", fmt.Sprintf("%d.json", revision)), r.state); err != nil {
			return err
		}
		next["architecture"] = result["architecture"]
		if ui, ok := result["display_overlay"].(map[string]any); ok {
			if err = bindUI(next, ui); err != nil {
				return err
			}
		} else {
			return errors.New("revised architecture display translation is missing")
		}
		next["revision"] = json.Number(fmt.Sprintf("%d", revision+1))
		next["approved"] = false
		delete(next, "approval")
	}
	entry := findEntry(next, id)
	if entry == nil {
		return errors.New("request identity disappeared")
	}
	entry["status"] = result["status"]
	entry["reply"] = result["reply"]
	entry["questions"] = result["questions"]
	entry["resolved"] = result["status"] != "needs_clarification"
	entry["receipt"] = map[string]any{"provider": result["provider"], "session_id": result["session_id"]}
	if entry["resolved"] == true {
		if prior, ok := envelope["prior_requests"].([]any); ok {
			for _, value := range prior {
				previous := findEntry(next, value.(map[string]any)["id"].(string))
				if previous != nil && previous["resolved"] != true {
					previous["resolved"] = true
					previous["superseded_by"] = id
				}
			}
		}
	}
	if err := r.commit(next); err != nil {
		return err
	}
	if changed {
		r.changes, _ = r.revisionChanges()
	}
	return nil
}

func checkResult(envelope, result map[string]any, layouts map[string]Layout) error {
	provider, _ := result["provider"].(string)
	if provider != "codex" && provider != "claude" && provider != "agy" && provider != "opencode" {
		return errors.New("Marshal provider receipt is invalid")
	}
	if !nonempty(result["session_id"]) || !nonempty(result["reply"]) {
		return errors.New("Marshal reply or actual session receipt is missing")
	}
	status, _ := result["status"].(string)
	if status != "answered" && status != "needs_clarification" && status != "proposed_change" {
		return errors.New("invalid Marshal feedback status")
	}
	questions, ok := result["questions"].([]any)
	if !ok {
		return errors.New("clarification questions must be an array")
	}
	for _, question := range questions {
		if !nonempty(question) {
			return errors.New("clarification questions must be nonempty strings")
		}
	}
	if (status == "needs_clarification") != (len(questions) > 0) {
		return errors.New("open clarification questions prohibit applying a change")
	}
	before := envelope["architecture"].(map[string]any)
	after, ok := result["architecture"].(map[string]any)
	if !ok {
		return errors.New("Marshal architecture result is missing")
	}
	if err := validateArchitecture(after); err != nil {
		return err
	}
	if err := validateLayouts(after, layouts); err != nil {
		return err
	}
	changed := !equalJSON(before, after)
	if envelope["derived"] != nil && (changed || status == "proposed_change") {
		return errors.New("a request about derived code cannot change the architecture")
	}
	if status != "proposed_change" || envelope["request_type"] == "comment" {
		if changed {
			return errors.New("a comment or clarification cannot change architecture")
		}
		if status == "proposed_change" {
			return errors.New("comment cannot propose an architecture change")
		}
		return nil
	}
	if !changed {
		return errors.New("proposed change did not change the selected architecture")
	}
	selection := envelope["selection"].(map[string]any)
	for _, collection := range []string{"components", "connections"} {
		allowed := map[string]bool{}
		for _, value := range selection[collection].([]any) {
			allowed[value.(map[string]any)["id"].(string)] = true
		}
		old, next := before[collection].([]any), after[collection].([]any)
		if len(old) != len(next) {
			return errors.New("change added or removed architecture objects")
		}
		for i, value := range old {
			original, proposed := value.(map[string]any), next[i].(map[string]any)
			id := original["id"].(string)
			if id != proposed["id"] || (!allowed[id] && !equalJSON(original, proposed)) {
				return errors.New("change edited an unselected object or stable object order")
			}
			if collection == "connections" && (original["source"] != proposed["source"] || original["target"] != proposed["target"]) {
				return errors.New("changing endpoints requires a separate topology review")
			}
			if collection == "components" && original["parent"] != proposed["parent"] {
				return errors.New("moving a part into another part requires a new project summary")
			}
		}
	}
	if len(before) != len(after) {
		return errors.New("change added or removed project fields")
	}
	for key, value := range before {
		// source_contract names the project contract a page was built from;
		// a change answered with a revised contract moves it to that revision.
		if key != "components" && key != "connections" && key != "source_contract" && !equalJSON(value, after[key]) {
			return errors.New("change edited unselected project fields")
		}
	}
	return nil
}

func findEntry(state map[string]any, id string) map[string]any {
	for _, value := range state["comments"].([]any) {
		entry := value.(map[string]any)
		if entry["id"] == id {
			return entry
		}
	}
	return nil
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func ensurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return errors.New("review state directory must be private and nonsymlink")
	}
	return nil
}

// MaxStateBytes bounds every review file, for the review itself and for
// every runtime reader of state.json. A state the review writes must stay
// readable everywhere: a smaller reader limit once refused a saved, accepted
// architecture of a few hundred parts and links as "policy denied".
const MaxStateBytes = 1_000_000

// ErrStateTooLarge refuses a write a reader would not accept.
var ErrStateTooLarge = errors.New("architecture review is too large")

func readPrivate(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > MaxStateBytes {
		return nil, errors.New("review file must be private, regular and bounded")
	}
	return os.ReadFile(path)
}
func writePrivate(path string, value any) error {
	if err := ensurePrivateDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	data, err := canonicalJSON(value)
	if err != nil {
		return err
	}
	if len(data) > MaxStateBytes {
		return fmt.Errorf("%w: %d KB, limit %d KB; split the architecture into fewer parts and links", ErrStateTooLarge, len(data)/1000, MaxStateBytes/1000)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".review-*.tmp")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// CodeView derives the read-only code level of one part of the current
// architecture (dir opens one of its packages). Parts with declared sub-parts
// have a reviewed sub-architecture instead. Results are cached 30 seconds.
func (r *Review) CodeView(ctx context.Context, part, dir string) (*CodeView, error) {
	r.mu.Lock()
	architecture, _ := r.state["architecture"].(map[string]any)
	// A compiled architecture is read under the exact scope it is checked
	// with.
	_, compiled := architecture["compiled"].(map[string]any)
	var paths []string
	found, parent := false, false
	for _, value := range architecture["components"].([]any) {
		c := value.(map[string]any)
		if c["parent"] == part {
			parent = true
		}
		if c["id"] != part {
			continue
		}
		found = true
		files, _ := c["files"].([]any)
		for _, f := range files {
			if text, ok := f.(string); ok {
				paths = append(paths, text)
			}
		}
	}
	key := part + "\n" + dir
	if entry, ok := r.codeViews[key]; ok && time.Since(entry.at) < 30*time.Second {
		r.mu.Unlock()
		return entry.view, nil
	}
	r.mu.Unlock()
	if !found {
		return nil, errors.New("no such part")
	}
	if parent {
		return nil, errors.New("this part has a reviewed sub-architecture")
	}
	if r.config.CodeRoot == "" {
		return &CodeView{Derived: true, Part: part, Kind: "empty", Architecture: map[string]any{"title": part, "purpose": "Derived from code, not reviewed", "components": []any{}, "connections": []any{}}}, nil
	}
	view, err := DeriveCodeViewIn(ctx, r.config.CodeRoot, part, paths, dir, compiled)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.codeViews == nil || len(r.codeViews) > 256 {
		r.codeViews = map[string]codeViewEntry{}
	}
	r.codeViews[key] = codeViewEntry{time.Now(), view}
	r.mu.Unlock()
	return view, nil
}

// derivedValue keeps a missing derived record and a nil one equal.
func derivedValue(record map[string]any) any {
	if record == nil {
		return nil
	}
	return record
}
