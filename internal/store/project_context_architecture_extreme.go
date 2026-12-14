//go:build !governed

package store

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/verification"
)

// These records are observation DATA, never proof of a live invocation or an
// authority grant. Only the authenticated runtime producer may call the writer
// after checking its unexported successful-turn token and owned source/run fence.
type ProjectArchitectureInvocation struct {
	ID, Provider, ObservedModel, SessionID, PriorSessionID string
	BinaryDigest, InputDigest, OutputDigest, PayloadDigest string
	SourceHead, WorkspaceTree, ContextReceiptID            string
	StartedAt, FinishedAt                                  time.Time
}
type ProjectArchitectureAssessment struct {
	ObligationID, Status, Reason string
	EvidenceRefs                 []string
}
type ProjectArchitectureObservation struct {
	ID, VerificationID  string
	VerificationVersion int64
	InputDigest         string
	Invocation          ProjectArchitectureInvocation
	Assessments         []ProjectArchitectureAssessment
	// ResolvedCites are the file-line citations the runtime found in the
	// reviewed source (the file exists at SourceHead and holds the cited
	// lines). A citation outside this set is never evidence.
	ResolvedCites []string `json:",omitempty"`
	// GroupDigests bind the independently captured reviews in diff order.
	GroupDigests []string `json:",omitempty"`
	// On overflow the full audit data is stored in numbered companion events.
	Archive *architectureAuditArchive `json:"archive,omitempty"`
}
type architectureAuditArchive struct {
	Digest             string         `json:"digest"`
	AssessmentsOmitted int            `json:"assessments_omitted,omitempty"`
	OmittedStatuses    map[string]int `json:"omitted_statuses,omitempty"`
	OlderOmitted       int            `json:"older_omitted"`
	GroupsOmitted      int            `json:"groups_omitted,omitempty"`
	CitesOmitted       int            `json:"cites_omitted,omitempty"`
	RefsOmitted        int            `json:"refs_omitted,omitempty"`
}
type ProjectArchitectureReviewInput struct {
	Binding                                         verification.Binding
	VerificationID                                  string
	VerificationVersion                             int64
	Contract                                        projectcontext.ContractRef
	PlanDigest, SessionDigest, BundleDigest, Digest string
	Obligations                                     []string
	EvidenceRefs                                    []string
	Packet                                          projectcontext.Packet
	// Derived from the digest-bound packet. Like Packet.Text, this view
	// is only for the reviewer and is never persisted in audit records.
	ScopedInvariants map[string]string `json:"-"`
}

func (input *ProjectArchitectureReviewInput) addInvariants(rules []string, suggested map[int]string) {
	for i, rule := range rules {
		if _, ok := suggested[i]; ok {
			continue
		}
		project := projectcontext.ProjectInvariant(rule)
		if project == "" {
			continue
		}
		id := fmt.Sprintf("invariant:%d", i)
		input.Obligations = append(input.Obligations, id)
		if project != rule {
			if input.ScopedInvariants == nil {
				input.ScopedInvariants = make(map[string]string)
			}
			input.ScopedInvariants[id] = project
		}
	}
}

type projectArchitectureEvidenceRecord struct {
	ReceiptID                   string                              `json:"receipt_id"`
	Input                       ProjectArchitectureReviewInput      `json:"input"`
	CompatibilityEvidenceDigest string                              `json:"compatibility_evidence_digest"`
	Observation                 ProjectArchitectureObservation      `json:"observation"`
	Audience                    ProjectContextAudience              `json:"audience"`
	Authority                   *ProjectContextAuthorityObservation `json:"authority"`
}

// Large, repetitive lists of obligation IDs and citations can overflow the
// audit record even after a successful review. Only change their storage
// encoding. Digests and completion replay use the original typed values.
const maxDecodedArchitectureValue = 8 << 20

func architectureStorageValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDecodedArchitectureValue {
		// Too large to unpack safely. Keep the original for the audit pages
		// and let the event byte limit force a smaller inline record.
		return json.RawMessage(raw), nil
	}
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err = w.Write(raw); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeArchitectureAudit(data map[string]any, input ProjectArchitectureReviewInput, obs ProjectArchitectureObservation, packed bool) ([]byte, string, error) {
	var digest string
	if _, receipt := data["input"]; receipt {
		digest = projectcontext.Digest("marshal.project.architecture.observation.v1", struct {
			Input       string
			Observation ProjectArchitectureObservation
		}{input.Digest, obs})
		data["compatibility_evidence_digest"] = digest
	}
	data["observation"] = obs
	if packed {
		value, err := architectureStorageValue(obs)
		if err != nil {
			return nil, "", err
		}
		data["observation"] = value
	}
	raw, err := json.Marshal(data)
	return raw, digest, err
}

// appendArchitectureAudit runs only after full coverage and outcome validation.
// The archive binds the complete validated event to the receipt in the same
// transaction. Only the inline view can omit assessments, never the review.
func (s *Store) appendArchitectureAudit(ctx context.Context, tx *sql.Tx, event model.Event, input ProjectArchitectureReviewInput, obs ProjectArchitectureObservation) (string, error) {
	data := event.Data
	_, receipt := data["input"]
	raw, digest, err := encodeArchitectureAudit(data, input, obs, !receipt)
	if err != nil {
		return "", err
	}
	if receipt && len(raw) > projectcontext.MaximumPacketBytes {
		data["input"], err = architectureStorageValue(input)
		if err != nil {
			return "", err
		}
		raw, digest, err = encodeArchitectureAudit(data, input, obs, true)
		if err != nil {
			return "", err
		}
	}
	if len(raw) <= projectcontext.MaximumPacketBytes {
		return digest, s.AppendEvent(ctx, tx, event)
	}

	obs.Archive = &architectureAuditArchive{Digest: projectcontext.Digest("marshal.architecture.audit.v1", json.RawMessage(raw))}
	// Leave space for base64 expansion and the event metadata.
	const pageBytes = projectcontext.MaximumPacketBytes / 2
	for offset := 0; offset < len(raw); offset += pageBytes {
		page := model.Event{ID: fmt.Sprintf("%s-page-%d", event.ID, offset/pageBytes), ProjectID: event.ProjectID, Timestamp: event.Timestamp, Type: "PROJECT_ARCHITECTURE_AUDIT_PAGE", Data: map[string]any{
			"digest": obs.Archive.Digest, "offset": offset, "total": len(raw), "data": raw[offset:min(offset+pageBytes, len(raw))],
		}}
		if err := s.AppendEvent(ctx, tx, page); err != nil {
			return "", err
		}
	}
	const inlineAssessments = 1024
	if len(obs.Assessments) > inlineAssessments {
		return s.appendArchitectureSummary(ctx, tx, event, input, obs, inlineAssessments)
	}
	original := obs.Assessments
	obs.Assessments = append([]ProjectArchitectureAssessment(nil), original...)
	offered := map[string]bool{"result:" + obs.Invocation.SourceHead: true}
	workspace := false
	for _, ref := range input.EvidenceRefs {
		offered[ref] = true
		workspace = workspace || strings.HasPrefix(ref, "workspace:")
	}
	for _, ref := range obs.ResolvedCites {
		if workspace && architectureFileLine.MatchString(ref) {
			offered[ref] = true
		}
	}
	// Move the oldest details first, measuring the encoded event each time.
	for divisor := 2; ; divisor *= 2 {
		changed := false
		cut := len(original) - len(original)/divisor
		for i := obs.Archive.OlderOmitted; i < cut; i++ {
			a := &obs.Assessments[i]
			a.Reason = fmt.Sprintf("See audit %s assessment %d", obs.Archive.Digest, i)
			for _, ref := range a.EvidenceRefs {
				if offered[ref] {
					a.EvidenceRefs = []string{ref}
					break
				}
			}
			changed = true
		}
		obs.Archive.OlderOmitted = cut
		// Retain cited records regardless of age. The archive also binds the
		// original input digest if unused evidence references need paging.
		used := map[string]bool{}
		for _, a := range obs.Assessments {
			for _, ref := range a.EvidenceRefs {
				used[ref] = true
			}
		}
		trim := func(list []string, omitted *int, preserveCites bool) []string {
			var recent []string
			drop := (len(list) + 1) / 2
			for _, ref := range list {
				if drop > 0 && !(preserveCites && (used[ref] || strings.HasPrefix(ref, "workspace:"))) {
					drop--
					*omitted++
					changed = true
					continue
				}
				recent = append(recent, ref)
			}
			return recent
		}
		obs.GroupDigests = trim(obs.GroupDigests, &obs.Archive.GroupsOmitted, false)
		obs.ResolvedCites = trim(obs.ResolvedCites, &obs.Archive.CitesOmitted, true)
		if receipt && !changed {
			input.EvidenceRefs = trim(input.EvidenceRefs, &obs.Archive.RefsOmitted, true)
			input.Digest = ""
			input.Digest = projectcontext.Digest("marshal.project.architecture.input.v1", input)
			obs.InputDigest = input.Digest
			data["input"], err = architectureStorageValue(input)
			if err != nil {
				return "", err
			}
		}
		raw, digest, err = encodeArchitectureAudit(data, input, obs, true)
		if err != nil {
			return "", err
		}
		if len(raw) <= projectcontext.MaximumPacketBytes {
			if _, err := projectArchitectureOutcome(input, obs); err != nil {
				return "", err
			}
			return digest, s.AppendEvent(ctx, tx, event)
		}
		if !changed {
			return s.appendArchitectureSummary(ctx, tx, event, input, obs, len(original)-1)
		}
	}
}

// Keep the newest suffix and its matching obligations, even if the reviewer
// returned assessments out of canonical order. The digest covers both the
// archive reference and the status counts so a paged refusal stays a refusal.
func (s *Store) appendArchitectureSummary(ctx context.Context, tx *sql.Tx, event model.Event, input ProjectArchitectureReviewInput, obs ProjectArchitectureObservation, limit int) (string, error) {
	_, receipt := event.Data["input"]
	expected, err := projectArchitectureOutcome(input, obs)
	if err != nil {
		return "", err
	}
	all := obs.Assessments
	refs, cites := input.EvidenceRefs, obs.ResolvedCites
	base := *obs.Archive
	encode := func(keep int) (int, string, error) {
		cut := len(all) - keep
		archive := base
		archive.AssessmentsOmitted = cut
		archive.OmittedStatuses = make(map[string]int)
		for _, a := range all[:cut] {
			archive.OmittedStatuses[a.Status]++
		}
		obs.Archive = &archive
		obs.Assessments = all[cut:]
		input.Obligations = make([]string, 0, keep)
		used := map[string]bool{}
		for _, a := range obs.Assessments {
			input.Obligations = append(input.Obligations, a.ObligationID)
			for _, ref := range a.EvidenceRefs {
				used[ref] = true
			}
		}
		sort.Strings(input.Obligations)
		filter := func(list []string, omitted *int) []string {
			var out []string
			for _, ref := range list {
				if used[ref] || strings.HasPrefix(ref, "workspace:") {
					out = append(out, ref)
				} else {
					*omitted++
				}
			}
			return out
		}
		obs.ResolvedCites = filter(cites, &archive.CitesOmitted)
		if receipt {
			input.EvidenceRefs = filter(refs, &archive.RefsOmitted)
			input.Digest = ""
			input.Digest = projectcontext.Digest("marshal.project.architecture.input.v1", input)
			obs.InputDigest = input.Digest
			value, err := architectureStorageValue(input)
			if err != nil {
				return 0, "", err
			}
			event.Data["input"] = value
		}
		raw, digest, err := encodeArchitectureAudit(event.Data, input, obs, true)
		return len(raw), digest, err
	}
	lo, hi := 0, max(0, limit)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		size, _, err := encode(mid)
		if err != nil {
			return "", err
		}
		if size > projectcontext.MaximumPacketBytes {
			hi = mid - 1
		} else {
			lo = mid
		}
	}
	size, digest, err := encode(lo)
	if err != nil {
		return "", err
	}
	if size > projectcontext.MaximumPacketBytes {
		return "", fmt.Errorf("architecture audit metadata exceeds %d bytes", projectcontext.MaximumPacketBytes)
	}
	actual, err := projectArchitectureOutcome(input, obs)
	if err != nil {
		return "", err
	}
	if actual != expected {
		return "", projectcontext.ErrInvalid
	}
	return digest, s.AppendEvent(ctx, tx, event)
}

func readArchitectureValue(data []byte, dst any) error {
	if len(data) > 0 && data[0] == '"' {
		var packed []byte
		if err := json.Unmarshal(data, &packed); err != nil {
			return err
		}
		r, err := zlib.NewReader(bytes.NewReader(packed))
		if err != nil {
			return err
		}
		defer r.Close()
		// Bound expansion of untrusted stored data independently of the
		// unchanged encoded event limit.
		data, err = io.ReadAll(io.LimitReader(r, maxDecodedArchitectureValue+1))
		if err != nil {
			return err
		}
		if len(data) > maxDecodedArchitectureValue {
			return projectcontext.ErrInvalid
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return projectcontext.ErrInvalid
	}
	return nil
}

func (v *ProjectArchitectureReviewInput) UnmarshalJSON(data []byte) error {
	type plain ProjectArchitectureReviewInput
	return readArchitectureValue(data, (*plain)(v))
}
func (v *ProjectArchitectureObservation) UnmarshalJSON(data []byte) error {
	type plain ProjectArchitectureObservation
	return readArchitectureValue(data, (*plain)(v))
}

func (s *Store) ReadProjectArchitectureReview(ctx context.Context, a ProjectContextAdmission, verificationID string, version int64, envelope verification.BundleEnvelope) (ProjectArchitectureReviewInput, error) {
	if err := s.freezeAcceptedRuleStanding(ctx, a.Binding.Project.CanonicalID); err != nil {
		return ProjectArchitectureReviewInput{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ProjectArchitectureReviewInput{}, err
	}
	defer tx.Rollback()
	input, err := readProjectArchitectureReviewTx(ctx, tx, a, verificationID, version, envelope)
	if err != nil {
		return ProjectArchitectureReviewInput{}, err
	}
	if err = tx.Commit(); err != nil {
		return ProjectArchitectureReviewInput{}, err
	}
	return input, nil
}

// This writer authenticates canonical SQL DATA, not a CLI. The application
// additionally spends its successful-turn token and holds its current owned
// owner/Engine/root/child/source fence. There is deliberately no MCP endpoint.
func (s *Store) CommitProjectArchitectureCompatibility(ctx context.Context, a ProjectContextAdmission, observation ProjectArchitectureObservation, envelope verification.BundleEnvelope) (projectcontext.Receipt, error) {
	return s.CommitProjectArchitectureGroups(ctx, a, observation, envelope, nil)
}

// CommitProjectArchitectureGroups binds every additional verdict to the
// selected observation in one transaction. No group can mint a partial pass.
func (s *Store) CommitProjectArchitectureGroups(ctx context.Context, a ProjectContextAdmission, observation ProjectArchitectureObservation, envelope verification.BundleEnvelope, groups []ProjectArchitectureObservation) (projectcontext.Receipt, error) {
	zero := projectcontext.Receipt{}
	if a.ExpectedAuthority == nil || a.ExpectedAuthority.Request.Purpose != ProjectContextAuthorityCompletion || observation.ID == "" || observation.Invocation.ID == "" || observation.Invocation.ContextReceiptID == "" {
		return zero, projectcontext.ErrInvalid
	}
	if err := s.freezeAcceptedRuleStanding(ctx, a.Binding.Project.CanonicalID); err != nil {
		return zero, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	// Reserve the writer BEFORE current contract/goal/plan/verifier reads.
	if _, err = tx.ExecContext(ctx, `UPDATE extreme_project_contract_active SET cas_version=cas_version WHERE project_id=?`, a.Binding.Project.CanonicalID); err != nil {
		return zero, err
	}
	input, err := readProjectArchitectureReviewTx(ctx, tx, a, observation.VerificationID, observation.VerificationVersion, envelope)
	if err != nil {
		return zero, err
	}
	if observation.InputDigest != input.Digest || a.ExpectedPacketDigest != input.Packet.Digest {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:100")
	}
	parent, err := readProjectContextReceiptTx(ctx, tx, observation.Invocation.ContextReceiptID)
	if err != nil {
		return zero, err
	}
	if parent.ID != a.ID || parent.Stage != "review" || a.Stage != "review" || parent.Outcome != "QUALIFIED" || parent.CurrentContract != input.Contract || parent.Binding != a.Binding || parent.PacketDigest != input.Packet.Digest || !reflect.DeepEqual(parent.Loaded, input.Packet.Loaded) || parent.RenderedBytes != input.Packet.Bytes || parent.RequiredCount != len(input.Packet.Loaded) || parent.IncludedCount != parent.RequiredCount || parent.ParentReceiptID != a.ParentReceiptID || a.Now.Before(parent.CheckedAt) || parent.ValidUntil != nil && !a.Now.Before(*parent.ValidUntil) {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:107")
	}
	inv := observation.Invocation
	if inv.PriorSessionID != "" || !projectArchitectureObject(inv.SourceHead) || inv.WorkspaceTree != input.Binding.TreeDigest || !projectCompletionEvidenceDigest(inv.BinaryDigest) || !projectCompletionEvidenceDigest(inv.InputDigest) || !projectCompletionEvidenceDigest(inv.OutputDigest) || !projectCompletionEvidenceDigest(inv.PayloadDigest) || inv.StartedAt.IsZero() || inv.StartedAt.Before(parent.CheckedAt) || inv.FinishedAt.Before(inv.StartedAt) || a.Now.Before(inv.FinishedAt) {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:111")
	}
	if inv.Provider != "codex" && inv.Provider != "claude" && inv.Provider != "agy" && inv.Provider != "opencode" {
		return zero, projectcontext.ErrInvalid
	}
	for _, text := range []string{observation.ID, inv.ID, inv.ObservedModel, inv.SessionID} {
		if len(text) > 512 || !utf8.ValidString(text) || strings.ContainsAny(text, "\x00\r\n") {
			return zero, projectcontext.ErrInvalid
		}
	}
	if parent.ValidUntil != nil && !inv.FinishedAt.Before(*parent.ValidUntil) {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:122")
	}
	var reused int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE event_id=?`, "architecture-invocation-"+inv.ID).Scan(&reused); err != nil || reused != 0 {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:126")
	}
	if inv.SessionID != "" {
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE event_id=?`, projectArchitectureSessionKey(inv)).Scan(&reused); err != nil || reused != 0 {
			return zero, projectcontext.Changed("project_context_architecture_extreme.go:130")
		}
	}
	outcome, err := projectArchitectureOutcome(input, observation)
	if err != nil {
		return zero, err
	}
	if len(observation.GroupDigests) != 0 || observation.Archive != nil {
		return zero, projectcontext.ErrInvalid
	}
	for _, g := range groups {
		other := g.Invocation
		if g.Archive != nil || g.VerificationID != observation.VerificationID || g.VerificationVersion != observation.VerificationVersion || other.SourceHead != inv.SourceHead || other.WorkspaceTree != inv.WorkspaceTree || other.Provider != inv.Provider || other.PriorSessionID != "" || other.BinaryDigest != inv.BinaryDigest {
			return zero, projectcontext.ErrInvalid
		}
		groupReceipt, err := readProjectContextReceiptTx(ctx, tx, other.ContextReceiptID)
		if err != nil {
			return zero, err
		}
		if groupReceipt.Binding != parent.Binding || groupReceipt.Stage != "review" || groupReceipt.Outcome != "QUALIFIED" || other.StartedAt.Before(groupReceipt.CheckedAt) || other.FinishedAt.Before(other.StartedAt) || other.FinishedAt.After(a.Now) || groupReceipt.ValidUntil != nil && !a.Now.Before(*groupReceipt.ValidUntil) {
			return zero, projectcontext.ErrReviewPending
		}
		status, err := projectArchitectureOutcome(input, g)
		if err != nil {
			return zero, err
		}
		if outcome == "COMPATIBLE" && status != "COMPATIBLE" {
			return zero, projectcontext.ErrReviewPending
		}
		d := projectcontext.Digest("marshal.architecture.group.v1", g)
		observation.GroupDigests = append(observation.GroupDigests, d)
		if g.ID == observation.ID {
			continue
		}
		event := model.Event{ID: "architecture-group-" + g.ID, ProjectID: a.Binding.Project.StorageID, Type: "PROJECT_ARCHITECTURE_GROUP_RECORDED", Timestamp: a.Now, Data: map[string]any{"receipt_id": observation.ID, "digest": d}}
		if _, err = s.appendArchitectureAudit(ctx, tx, event, input, g); err != nil {
			return zero, err
		}
		if err = s.AppendEvent(ctx, tx, model.Event{ID: projectArchitectureSessionKey(other), ProjectID: a.Binding.Project.StorageID, Type: "PROJECT_ARCHITECTURE_SESSION_BOUND", Timestamp: a.Now, Data: map[string]any{"receipt_id": observation.ID, "invocation_id": other.ID, "provider": other.Provider, "session_id": other.SessionID}}); err != nil {
			return zero, err
		}
	}
	input.Packet.Text = "" // Never persist a second copy of memory bodies/prompt.
	event := model.Event{ID: "architecture-receipt-" + observation.ID, ProjectID: a.Binding.Project.StorageID, Type: "PROJECT_ARCHITECTURE_COMPATIBILITY_RECORDED", Timestamp: a.Now, Data: map[string]any{"receipt_id": observation.ID, "input": input, "audience": a.Audience, "authority": a.ExpectedAuthority}}
	digest, err := s.appendArchitectureAudit(ctx, tx, event, input, observation)
	if err != nil {
		return zero, err
	}
	receipt := parent
	receipt.ID, receipt.Stage, receipt.ParentReceiptID = observation.ID, "architecture_compatibility", parent.ID
	receipt.Outcome, receipt.ReasonCode, receipt.CompatibilityEvidenceDigest = outcome, "CANONICAL_INDEPENDENT_ARCHITECTURE_OBSERVATION", digest
	receipt.CheckedAt = a.Now.UTC()
	bound, err := json.Marshal(receipt.Binding)
	if err != nil {
		return zero, err
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return zero, err
	}
	var expiry any
	if receipt.ValidUntil != nil {
		expiry = receipt.ValidUntil.UTC().Format(time.RFC3339Nano)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO extreme_project_context_receipts(receipt_id,project_id,contract_id,contract_revision,stage,parent_receipt_id,manifest_digest,packet_digest,binding_json,receipt_json,outcome,required_count,included_count,rendered_bytes,created_at,valid_until) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, receipt.ID, receipt.Binding.Project.CanonicalID, receipt.CurrentContract.ID, receipt.CurrentContract.Revision, receipt.Stage, parent.ID, receipt.Binding.ManifestDigest, receipt.PacketDigest, string(bound), string(raw), receipt.Outcome, receipt.RequiredCount, receipt.IncludedCount, receipt.RenderedBytes, receipt.CheckedAt.Format(time.RFC3339Nano), expiry); err != nil {
		return zero, err
	}
	if err = s.AppendEvent(ctx, tx, model.Event{ID: "architecture-invocation-" + inv.ID, ProjectID: a.Binding.Project.StorageID, Type: "PROJECT_ARCHITECTURE_INVOCATION_BOUND", Timestamp: a.Now, Data: map[string]any{"receipt_id": receipt.ID, "invocation_id": inv.ID}}); err != nil {
		return zero, err
	}
	if inv.SessionID != "" {
		if err = s.AppendEvent(ctx, tx, model.Event{ID: projectArchitectureSessionKey(inv), ProjectID: a.Binding.Project.StorageID, Type: "PROJECT_ARCHITECTURE_SESSION_BOUND", Timestamp: a.Now, Data: map[string]any{"receipt_id": receipt.ID, "invocation_id": inv.ID, "provider": inv.Provider, "session_id": inv.SessionID}}); err != nil {
			return zero, err
		}
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	return receipt, nil
}

func readProjectArchitectureReviewTx(ctx context.Context, tx *sql.Tx, a ProjectContextAdmission, verificationID string, version int64, envelope verification.BundleEnvelope) (ProjectArchitectureReviewInput, error) {
	zero := ProjectArchitectureReviewInput{}
	b := a.Binding
	if a.Now.IsZero() || a.ByteCap < 1 || a.ByteCap > projectcontext.MaximumPacketBytes || b.FormatVersion != projectcontext.FormatVersion || b.RunID == "" || b.RunVersion < 1 || b.TaskID != "" || b.CanonicalTaskID != "" || b.Provider != "" || b.Model != "" || b.Attempt != 0 || b.Principal == "" || b.Principal != a.Audience.Actor || b.Session == "" || !projectArchitectureTree(b.Tree) || verificationID == "" || version < 1 {
		return zero, projectcontext.ErrInvalid
	}
	contract, _, contractDigest, err := readProjectContract(ctx, tx, b.Project)
	if err != nil {
		return zero, err
	}
	ref := projectcontext.ContractRef{ID: contract.ID, Revision: contract.Revision, Digest: contractDigest}
	if b.Contract != ref {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:203")
	}
	if err = validateProjectContextPlan(ctx, tx, b); err != nil {
		return zero, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, `SELECT plan_json FROM execution_plans WHERE plan_id=? AND version=?`, b.PlanID, b.PlanVersion).Scan(&raw); err != nil {
		return zero, err
	}
	p, err := decodePlan(raw)
	if err != nil || (!p.DefersArchitecture() && (p.RequiredProjectContract == nil || *p.RequiredProjectContract != ref)) {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:214")
	}
	goal, err := readProjectContextGoal(ctx, tx, b, true)
	if err != nil {
		return zero, err
	}
	selection, err := projectcontext.PlanningSelection(contract)
	if err != nil || !reflect.DeepEqual(selection, a.Selection) {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:227")
	}
	snapshot, err := readProjectContextSnapshotBound(ctx, tx, b.Project, a.Audience, selection, a.Now, b.Contract)
	if err != nil {
		return zero, err
	}
	if snapshot.CurrentContract != ref || a.ExpectedStateDigest != snapshot.StateDigest || b.RequiredStateDigest != snapshot.StateDigest {
		return zero, projectcontext.Changed("project_context_architecture_extreme.go:234")
	}
	if expected := a.ExpectedAuthority; expected != nil {
		if expected.Request.Purpose != ProjectContextAuthorityCompletion || expected.CheckedAt.IsZero() || expected.CheckedAt.After(a.Now) || expected.ValidUntil != nil && !a.Now.Before(*expected.ValidUntil) || normalizeProjectAuthorityBinding(expected.Request.Binding) != normalizeProjectAuthorityBinding(b) {
			return zero, projectcontext.Changed("project_context_architecture_extreme.go:238")
		}
		current, err := readProjectContextAuthorityTx(ctx, tx, expected.Request, a.Now)
		if err != nil {
			return zero, err
		}
		if current.Digest != expected.Digest {
			return zero, projectcontext.Changed("project_context_architecture_extreme.go:245")
		}
	}
	packet, err := projectcontext.RenderWithPrefix(projectcontext.Manifest{Contract: contract, Goal: projectcontext.GoalFromCanonical(goal), Binding: b, Selection: selection, Records: snapshot.Records}, a.Prefix, a.ByteCap)
	if err != nil {
		return zero, err
	}
	var sessionRaw string
	if err = tx.QueryRowContext(ctx, `SELECT session_json FROM verification_sessions WHERE verification_id=? AND version=?`, verificationID, version).Scan(&sessionRaw); err != nil {
		return zero, verification.ErrConflict
	}
	var session verification.Session
	if json.Unmarshal([]byte(sessionRaw), &session) != nil || session.ID != verificationID || session.Version != version || verification.ValidateSession(session) != nil || session.CreatedAt.After(a.Now) || session.UpdatedAt.After(a.Now) || !projectCompletionVerificationBinding(b, session.Binding) || session.State != verification.VerifiedComplete || verification.Evaluate(session, session.Binding, a.Now) != verification.VerifiedComplete || envelope.Bundle.VerificationID != session.ID || envelope.Bundle.CreatedAt.After(a.Now) {
		return zero, verification.ErrBindingMismatch
	}
	if err = envelope.Bundle.Verify(envelope.Payloads, session.Binding); err != nil {
		return zero, err
	}
	input := ProjectArchitectureReviewInput{Binding: session.Binding, VerificationID: session.ID, VerificationVersion: session.Version, Contract: ref, PlanDigest: projectcontext.Digest("marshal.architecture.plan.v1", p), SessionDigest: projectcontext.Digest("marshal.architecture.verification.v1", session), BundleDigest: envelope.Bundle.ManifestDigest, Packet: packet}
	input.Obligations = []string{"purpose"}
	input.Obligations = append(input.Obligations, "goal:outcome")
	for i, constraint := range goal.Constraints {
		input.Obligations = append(input.Obligations, fmt.Sprintf("goal:constraint:%d:%s", i, constraint.ID))
	}
	for i := range goal.DoNotDo {
		input.Obligations = append(input.Obligations, fmt.Sprintf("goal:do_not_do:%d", i))
	}
	for i := range goal.SuccessCriteria {
		input.Obligations = append(input.Obligations, fmt.Sprintf("goal:criterion:%d", i))
	}
	for i := range goal.RequiredCriticalClaims {
		input.Obligations = append(input.Obligations, fmt.Sprintf("goal:critical_claim:%d", i))
	}
	if goal.ExpectedArtifact != "" {
		input.Obligations = append(input.Obligations, "goal:artifact")
	}
	for i := range goal.Scope {
		input.Obligations = append(input.Obligations, fmt.Sprintf("goal:scope:%d", i))
	}
	for _, component := range contract.Components {
		input.Obligations = append(input.Obligations, "component:"+component.ID)
	}
	// A project rule keeps its standing at acceptance. Suggestions and
	// descriptions of Marshal's checks do not bind the delivered project.
	// There is no Auto/Manual branch: the standing is the same in both modes.
	suggested, err := acceptedSuggestedInvariants(ctx, tx, contract)
	if err != nil {
		return zero, err
	}
	input.addInvariants(contract.Invariants, suggested)
	for i := range contract.ProhibitedChanges {
		input.Obligations = append(input.Obligations, fmt.Sprintf("prohibited:%d", i))
	}
	for i := range contract.SourceAnchors {
		input.Obligations = append(input.Obligations, fmt.Sprintf("source_anchor:%d", i))
	}
	for i := range contract.DecisionRefs {
		input.Obligations = append(input.Obligations, fmt.Sprintf("decision_ref:%d", i))
	}
	for _, ref := range contract.Required {
		if ref.Mandatory() {
			input.Obligations = append(input.Obligations, "memory:"+ref.ID)
		}
	}
	for _, task := range p.Tasks {
		input.Obligations = append(input.Obligations, "task:"+task.ID)
	}
	sort.Strings(input.Obligations)
	input.EvidenceRefs = []string{"workspace:" + b.Tree, "bundle:" + envelope.Bundle.ManifestDigest, fmt.Sprintf("verification:%s:%d", session.ID, session.Version)}
	for _, e := range session.Evidence {
		input.EvidenceRefs = append(input.EvidenceRefs, "evidence:"+e.ID)
	}
	for _, entry := range envelope.Bundle.Entries {
		input.EvidenceRefs = append(input.EvidenceRefs, "bundle-entry:"+entry.Path+":"+entry.Digest)
	}
	sort.Strings(input.EvidenceRefs)
	boundInput := input
	boundInput.Packet.Text = "" // Content is already bound by packet/manifest SHA.
	input.Digest = projectcontext.Digest("marshal.project.architecture.input.v1", boundInput)
	return input, nil
}

// architectureFileLine matches a reviewer's citation of a file line or line
// range in the reviewed workspace, such as calc.py:2 or pkg/x.go:10-14.
var architectureFileLine = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*\.[A-Za-z0-9]+:[0-9]+(-[0-9]+)?$`)

// ProjectArchitectureOutcome checks each group with the same obligations and
// evidence rules as the transactional writer. It grants no receipt.
func ProjectArchitectureOutcome(input ProjectArchitectureReviewInput, observation ProjectArchitectureObservation) (string, error) {
	return projectArchitectureOutcome(input, observation)
}

func projectArchitectureOutcome(input ProjectArchitectureReviewInput, observation ProjectArchitectureObservation) (string, error) {
	if len(observation.Assessments) != len(input.Obligations) {
		return "", projectcontext.Changed("project_context_architecture_extreme.go:327")
	}
	obligations := map[string]bool{}
	for _, id := range input.Obligations {
		if obligations[id] {
			return "", projectcontext.Changed("project_context_architecture_extreme.go:332")
		}
		obligations[id] = true
	}
	evidence := map[string]bool{}
	for _, ref := range input.EvidenceRefs {
		evidence[ref] = true
	}
	evidence["result:"+observation.Invocation.SourceHead] = true
	workspaceOffered := false
	for _, ref := range input.EvidenceRefs {
		workspaceOffered = workspaceOffered || strings.HasPrefix(ref, "workspace:")
	}
	resolved := map[string]bool{}
	for _, ref := range observation.ResolvedCites {
		resolved[ref] = true
	}
	seen := map[string]bool{}
	outcome := "COMPATIBLE"
	applyStatus := func(status string) error {
		switch status {
		case "PASS":
		case "FAIL":
			outcome = "INCOMPATIBLE"
		case "UNKNOWN":
			if outcome != "INCOMPATIBLE" {
				outcome = "UNKNOWN"
			}
		case "N/A":
			if outcome == "COMPATIBLE" {
				outcome = "NOT_APPLICABLE"
			}
		default:
			return projectcontext.ErrInvalid
		}
		return nil
	}
	if archive := observation.Archive; archive != nil {
		remaining := archive.AssessmentsOmitted
		for status, count := range archive.OmittedStatuses {
			if count <= 0 || count > remaining || applyStatus(status) != nil {
				return "", projectcontext.ErrInvalid
			}
			remaining -= count
		}
		if remaining != 0 || !projectCompletionEvidenceDigest(archive.Digest) {
			return "", projectcontext.ErrInvalid
		}
	}
	for _, assessment := range observation.Assessments {
		if !obligations[assessment.ObligationID] || seen[assessment.ObligationID] || strings.TrimSpace(assessment.Reason) == "" || len(assessment.Reason) > 2048 || !utf8.ValidString(assessment.Reason) || strings.ContainsRune(assessment.Reason, 0) || len(assessment.EvidenceRefs) > 64 {
			return "", projectcontext.Changed("project_context_architecture_extreme.go:345")
		}
		seen[assessment.ObligationID] = true
		// The assessment is bound to its obligation by obligation_id. Beside
		// the offered references a reviewer may also cite file lines
		// ("calc.py:2") or repeat one; unresolved ones are ignored. An
		// assessment with no concrete reference at all proves nothing and
		// refuses.
		concrete := false
		for _, ref := range assessment.EvidenceRefs {
			// A file-line citation ("calc.py:2") points into the bound
			// workspace the reviewer was given. It counts only when that
			// workspace is offered and the runtime resolved the cited file
			// and lines there: its shape alone proves nothing.
			if evidence[ref] || workspaceOffered && architectureFileLine.MatchString(ref) && resolved[ref] {
				concrete = true
				break
			}
		}
		if !concrete {
			return "", projectcontext.Changed("project_context_architecture_extreme.go: no offered evidence for " + assessment.ObligationID)
		}
		if err := applyStatus(assessment.Status); err != nil {
			return "", err
		}
	}
	if outcome == "COMPATIBLE" && (projectArchitectureUnknownIdentity(observation.Invocation.ObservedModel) || projectArchitectureUnknownIdentity(observation.Invocation.SessionID)) {
		outcome = "UNKNOWN"
	}
	return outcome, nil
}

func projectArchitectureUnknownIdentity(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "unknown", "n/a", "unavailable", "unresolved", "none":
		return true
	}
	return false
}
func projectArchitectureSessionKey(inv ProjectArchitectureInvocation) string {
	return "architecture-session-" + projectcontext.Digest("marshal.architecture.session.v1", struct{ Provider, Session string }{inv.Provider, inv.SessionID})[7:]
}

func projectArchitectureTree(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func projectArchitectureObject(s string) bool {
	if (len(s) != 40 && len(s) != 64) || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
