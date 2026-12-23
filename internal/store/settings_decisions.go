package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The decision log keeps what Marshal would choose for a setting, and why. It
// is a record only: writing to it changes no setting, no settings revision and
// no audit history, and an entry in it is never permission to act.

// ErrSettingDecisionFormat means a newer Marshal wrote the record.
var ErrSettingDecisionFormat = errors.New("setting decision was written by a newer Marshal")

// Limits of the decision log.
const (
	// MaxSettingDecisions is how many decisions a project keeps. The oldest
	// are removed first; the latest one of each setting is always kept.
	MaxSettingDecisions = 4096
	// MaxSettingDecisionPage is the most records one read returns.
	MaxSettingDecisionPage = 256

	maxDecisionSettings = 512
	maxDecisionInputs   = 32
	maxDecisionRejected = 16
	maxDecisionBytes    = 8 << 10
	maxDecisionText     = 500

	settingDecisionFormat = 1
)

// An existing table must match these statements exactly, or the project does not
// open. Put new fields in data_json, never in new columns.
const settingDecisionSchema = `CREATE TABLE IF NOT EXISTS setting_decisions (
		project_id TEXT NOT NULL,
		seq INTEGER NOT NULL,
		data_json TEXT NOT NULL,
		PRIMARY KEY (project_id, seq)
	);
	CREATE TABLE IF NOT EXISTS setting_decision_latest (
		project_id TEXT NOT NULL,
		scope TEXT NOT NULL,
		setting_key TEXT NOT NULL,
		seq INTEGER NOT NULL,
		identity TEXT NOT NULL,
		data_json TEXT NOT NULL,
		PRIMARY KEY (project_id, scope, setting_key)
	);
	CREATE TABLE IF NOT EXISTS setting_decision_heads (
		project_id TEXT PRIMARY KEY,
		latest_seq INTEGER NOT NULL,
		cut_seq INTEGER NOT NULL
	);`

// SettingValueState tells a missing reading, a setting left blank and a value apart.
type SettingValueState string

const (
	SettingValueUnknown SettingValueState = "unknown"
	SettingValueUnset   SettingValueState = "unset"
	SettingValueSet     SettingValueState = "set"
)

// SettingDecisionValue is a value as the settings catalogue writes it. The zero
// value is unknown.
type SettingDecisionValue struct {
	State SettingValueState `json:"state"`
	Text  string            `json:"text,omitempty"`
}

// SettingDecisionInput is one measured fact a decision was based on.
type SettingDecisionInput struct {
	Name       string               `json:"name"`
	Source     string               `json:"source"`
	Value      SettingDecisionValue `json:"value"`
	Stale      bool                 `json:"stale,omitempty"`
	ObservedAt time.Time            `json:"observedAt,omitzero"`
}

// SettingDecisionRejected is a value the rule did not choose, with a reason code.
type SettingDecisionRejected struct {
	Value  SettingDecisionValue `json:"value"`
	Reason string               `json:"reason"`
}

// SettingDecisionOutcome says what happened with a decision.
type SettingDecisionOutcome string

// SettingDecisionObserved means the choice was only written down.
const SettingDecisionObserved SettingDecisionOutcome = "observed"

// SettingDecision is one choice of a rule for one setting. Names, sources,
// reasons and the rule are short lower-case codes. No field may carry command
// output, a prompt, a path, an account or a credential.
type SettingDecision struct {
	// Seq, Supersedes, Edition and InputsDigest are filled in by the store.
	Seq          int64  `json:"seq"`
	Supersedes   int64  `json:"supersedes,omitempty"` // previous decision for this setting
	Edition      string `json:"edition"`
	InputsDigest string `json:"inputsDigest"`

	HostEpoch string           `json:"hostEpoch"` // which run of the host decided
	At        time.Time        `json:"at"`
	RunID     string           `json:"runId,omitempty"`
	AttemptID string           `json:"attemptId,omitempty"`
	Mode      marshal.WorkMode `json:"mode"`
	Revision  int64            `json:"revision"` // settings revision that was read

	Scope   string                  `json:"scope"` // project or user
	Key     string                  `json:"key"`
	Decider settingscatalog.Decider `json:"decider,omitempty"`
	Pin     string                  `json:"pin,omitempty"` // where the owner's own value comes from, if there is one

	Stored    SettingDecisionValue   `json:"stored"`    // the saved value
	Effective SettingDecisionValue   `json:"effective"` // the value in use
	Proposed  SettingDecisionValue   `json:"proposed"`  // unknown when the rule could not choose
	Effect    settingscatalog.Effect `json:"effect,omitempty"`

	Rule        string                    `json:"rule"`
	RuleVersion string                    `json:"ruleVersion"`
	Inputs      []SettingDecisionInput    `json:"inputs,omitempty"`
	Rejected    []SettingDecisionRejected `json:"rejected,omitempty"`
	Why         string                    `json:"why"` // one line
	Outcome     SettingDecisionOutcome    `json:"outcome"`
}

// ID identifies the decision, also after an older copy of the project state was
// restored and numbers are used again: a restore needs a new host run.
func (d SettingDecision) ID() string { return fmt.Sprintf("%s-%d", d.HostEpoch, d.Seq) }

type settingDecisionRecord struct {
	Format int `json:"format"`
	SettingDecision
}

// SettingDecisionReset says why a read did not continue at the caller's position.
type SettingDecisionReset string

const (
	SettingDecisionResetNone SettingDecisionReset = ""
	// SettingDecisionResetCut means records after the position were removed.
	SettingDecisionResetCut SettingDecisionReset = "cut"
	// SettingDecisionResetAhead means the log ends before the position, as after
	// an older copy of the project state was restored.
	SettingDecisionResetAhead SettingDecisionReset = "ahead"
)

// SettingDecisionPage is a part of the log, oldest first.
type SettingDecisionPage struct {
	Records []SettingDecision
	// Next is the position to continue from. The page is the last one when it
	// equals Head.
	Next, Head int64
	// CutThrough is the last number that was removed to bound the log.
	CutThrough int64
	Reset      SettingDecisionReset
	// Missing counts records of this page that should be there and are not.
	Missing int64
}

// RecordSettingDecision adds a decision to the log. It writes nothing and
// returns false with the earlier record when the setting's latest decision is
// the same. Times, readings, the reason text and the settings revision do not
// make a decision different; another host run, run or attempt does.
func (s *Store) RecordSettingDecision(ctx context.Context, projectID string, d SettingDecision) (SettingDecision, bool, error) {
	if projectID == "" {
		return SettingDecision{}, false, fmt.Errorf("%w: missing project", model.ErrInvalid)
	}
	d, err := d.normalized()
	if err != nil {
		return SettingDecision{}, false, fmt.Errorf("%w: setting decision: %w", model.ErrInvalid, err)
	}
	identity, err := d.identity()
	if err != nil {
		return SettingDecision{}, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
	}
	defer tx.Rollback()

	var lastIdentity, lastRaw string
	err = tx.QueryRowContext(ctx, `SELECT seq, identity, data_json FROM setting_decision_latest
		WHERE project_id=? AND scope=? AND setting_key=?`, projectID, d.Scope, d.Key).Scan(&d.Supersedes, &lastIdentity, &lastRaw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var settings int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM setting_decision_latest WHERE project_id=?`, projectID).Scan(&settings); err != nil {
			return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
		}
		if settings >= maxDecisionSettings {
			return SettingDecision{}, false, fmt.Errorf("%w: setting decision: too many settings", model.ErrInvalid)
		}
	case err != nil:
		return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
	case lastIdentity == identity:
		last, err := decodeSettingDecision(lastRaw)
		return last, false, err
	}

	if err := tx.QueryRowContext(ctx, `INSERT INTO setting_decision_heads(project_id, latest_seq, cut_seq) VALUES(?, 1, 0)
		ON CONFLICT(project_id) DO UPDATE SET latest_seq=latest_seq+1, cut_seq=max(cut_seq, latest_seq+1-?)
		RETURNING latest_seq`, projectID, MaxSettingDecisions).Scan(&d.Seq); err != nil {
		return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
	}
	raw, err := json.Marshal(settingDecisionRecord{Format: settingDecisionFormat, SettingDecision: d})
	if err != nil {
		return SettingDecision{}, false, err
	}
	if len(raw) > maxDecisionBytes {
		return SettingDecision{}, false, fmt.Errorf("%w: setting decision: record is too large", model.ErrInvalid)
	}
	for _, write := range []struct {
		statement string
		args      []any
	}{
		{`INSERT INTO setting_decisions(project_id, seq, data_json) VALUES(?, ?, ?)`, []any{projectID, d.Seq, string(raw)}},
		{`INSERT INTO setting_decision_latest(project_id, scope, setting_key, seq, identity, data_json) VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(project_id, scope, setting_key) DO UPDATE SET seq=excluded.seq, identity=excluded.identity, data_json=excluded.data_json`,
			[]any{projectID, d.Scope, d.Key, d.Seq, identity, string(raw)}},
		{`DELETE FROM setting_decisions WHERE project_id=? AND seq<=?`, []any{projectID, d.Seq - MaxSettingDecisions}},
	} {
		if _, err := tx.ExecContext(ctx, write.statement, write.args...); err != nil {
			return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return SettingDecision{}, false, fmt.Errorf("record setting decision: %w", err)
	}
	return d, true, nil
}

// SettingDecisions reads the log after a position, 0 being its start. A limit
// of 0 means MaxSettingDecisionPage.
func (s *Store) SettingDecisions(ctx context.Context, projectID string, after int64, limit int) (SettingDecisionPage, error) {
	if projectID == "" || after < 0 || limit < 0 || limit > MaxSettingDecisionPage {
		return SettingDecisionPage{}, fmt.Errorf("%w: setting decision range", model.ErrInvalid)
	}
	if limit == 0 {
		limit = MaxSettingDecisionPage
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SettingDecisionPage{}, err
	}
	defer tx.Rollback()

	var page SettingDecisionPage
	err = tx.QueryRowContext(ctx, `SELECT latest_seq, cut_seq FROM setting_decision_heads WHERE project_id=?`, projectID).Scan(&page.Head, &page.CutThrough)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SettingDecisionPage{}, err
	}
	switch {
	case after > page.Head:
		after, page.Reset = page.CutThrough, SettingDecisionResetAhead
	case after < page.CutThrough:
		after, page.Reset = page.CutThrough, SettingDecisionResetCut
	}
	page.Records, err = readSettingDecisions(tx.QueryContext(ctx, `SELECT data_json FROM setting_decisions
		WHERE project_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?`, projectID, after, page.Head, limit))
	if err != nil {
		return SettingDecisionPage{}, err
	}
	page.Next = page.Head
	if len(page.Records) == limit {
		page.Next = page.Records[limit-1].Seq
	}
	page.Missing = page.Next - after - int64(len(page.Records))
	return page, nil
}

// LatestSettingDecisions returns the latest decision of every setting, by scope
// and key, however old it is.
func (s *Store) LatestSettingDecisions(ctx context.Context, projectID string) ([]SettingDecision, error) {
	latest, err := readSettingDecisions(s.db.QueryContext(ctx, `SELECT data_json FROM setting_decision_latest
		WHERE project_id=? ORDER BY scope, setting_key`, projectID))
	if err != nil {
		// A project that this version has not opened yet has no log.
		var exists bool
		if s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='setting_decision_latest')`).Scan(&exists) == nil && !exists {
			return []SettingDecision{}, nil
		}
	}
	return latest, err
}

func readSettingDecisions(rows *sql.Rows, err error) ([]SettingDecision, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SettingDecision{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		d, err := decodeSettingDecision(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func decodeSettingDecision(raw string) (SettingDecision, error) {
	// The format comes first: a newer record may not fit the fields below.
	var header struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal([]byte(raw), &header); err != nil {
		return SettingDecision{}, fmt.Errorf("read setting decision: %w", err)
	}
	if header.Format > settingDecisionFormat {
		return SettingDecision{}, ErrSettingDecisionFormat
	}
	var record settingDecisionRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return SettingDecision{}, fmt.Errorf("read setting decision: %w", err)
	}
	return record.SettingDecision, nil
}

// identity is a digest of what makes a decision different from the one before it.
func (d SettingDecision) identity() (string, error) {
	d.Seq, d.Supersedes, d.Revision, d.At, d.Why, d.InputsDigest = 0, 0, 0, time.Time{}, "", ""
	d.Inputs = slices.Clone(d.Inputs)
	for i := range d.Inputs {
		d.Inputs[i].Value.Text, d.Inputs[i].ObservedAt = "", time.Time{}
	}
	return jsonDigest(d)
}

func jsonDigest(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

var (
	decisionCode = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	decisionID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	// decisionPath finds an absolute or home path. A model name such as
	// vendor/model and a single command such as /marshal are not paths.
	decisionPath = regexp.MustCompile("(?:^|[\\s\"'`=:(\\[,<])(?:~[/\\\\]|(?:[A-Za-z]:)?[/\\\\][^\\s/\\\\]+[/\\\\])")
)

// normalized checks a decision and returns the form that is stored: private
// values masked, inputs in name order and times in UTC. Errors never repeat a
// value.
func (d SettingDecision) normalized() (SettingDecision, error) {
	d.Seq, d.Supersedes = 0, 0
	d.Edition = "governed"
	if marshal.ManualSafeguardsOptional {
		d.Edition = "default"
	}
	switch d.Key {
	case settingscatalog.WorkerTestCommandKey, settingscatalog.WorkerCommandsKey, settingscatalog.WorkerDirsKey:
		return d, errors.New("this setting holds commands or folders and is the owner's alone")
	}
	for _, code := range []struct{ name, value string }{{"key", d.Key}, {"rule", d.Rule}, {"rule version", d.RuleVersion}} {
		if !cleanCode(code.value) {
			return d, fmt.Errorf("invalid %s", code.name)
		}
	}
	switch {
	case d.Scope != "project" && d.Scope != "user":
		return d, errors.New("invalid scope")
	case d.Mode != marshal.WorkModeAuto && d.Mode != marshal.WorkModeManual:
		return d, errors.New("invalid mode")
	case d.Outcome != SettingDecisionObserved:
		return d, errors.New("invalid outcome")
	case !decisionID.MatchString(d.HostEpoch):
		return d, errors.New("invalid host epoch")
	case d.RunID != "" && !decisionID.MatchString(d.RunID), d.AttemptID != "" && !decisionID.MatchString(d.AttemptID):
		return d, errors.New("invalid run or attempt")
	case d.Pin != "" && !cleanCode(d.Pin):
		return d, errors.New("invalid pin")
	case d.At.IsZero():
		return d, errors.New("missing time")
	case d.Revision < 0:
		return d, errors.New("invalid revision")
	case len(d.Inputs) > maxDecisionInputs || len(d.Rejected) > maxDecisionRejected:
		return d, errors.New("too many inputs or rejected values")
	}
	switch d.Decider {
	case "", settingscatalog.DeciderAuto, settingscatalog.DeciderAutoOwner, settingscatalog.DeciderOwner, settingscatalog.DeciderFixed, settingscatalog.DeciderInternal:
	default:
		return d, errors.New("invalid decider")
	}
	switch d.Effect {
	case settingscatalog.EffectUnknown, settingscatalog.EffectSame, settingscatalog.EffectStronger, settingscatalog.EffectWeaker, settingscatalog.EffectMixed, settingscatalog.EffectIncomparable:
	default:
		return d, errors.New("invalid effect")
	}
	d.At = d.At.UTC()
	var err error
	if d.Why, err = decisionText(d.Why); err != nil {
		return d, fmt.Errorf("reason text: %w", err)
	}
	for _, v := range []*SettingDecisionValue{&d.Stored, &d.Effective, &d.Proposed} {
		if *v, err = v.normalized(); err != nil {
			return d, err
		}
	}
	d.Rejected = slices.Clone(d.Rejected)
	for i := range d.Rejected {
		r := &d.Rejected[i]
		if !cleanCode(r.Reason) {
			return d, errors.New("invalid reason for a rejected value")
		}
		if r.Value, err = r.Value.normalized(); err != nil {
			return d, err
		}
	}
	d.Inputs = slices.Clone(d.Inputs)
	slices.SortFunc(d.Inputs, func(a, b SettingDecisionInput) int { return strings.Compare(a.Name, b.Name) })
	readings := slices.Clone(d.Inputs)
	for i := range d.Inputs {
		in := &d.Inputs[i]
		if !cleanCode(in.Name) || !cleanCode(in.Source) {
			return d, errors.New("invalid input name or source")
		}
		if i > 0 && d.Inputs[i-1].Name == in.Name {
			return d, errors.New("an input is given twice")
		}
		if in.Value, err = in.Value.normalized(); err != nil {
			return d, err
		}
		in.ObservedAt = in.ObservedAt.UTC()
		readings[i] = *in
		readings[i].ObservedAt = time.Time{}
	}
	d.InputsDigest, err = jsonDigest(readings)
	return d, err
}

func (v SettingDecisionValue) normalized() (SettingDecisionValue, error) {
	switch v.State {
	case "", SettingValueUnknown, SettingValueUnset:
		if v.Text != "" {
			return SettingDecisionValue{}, errors.New("an unknown or unset value has no text")
		}
		if v.State == "" {
			v.State = SettingValueUnknown
		}
		return v, nil
	case SettingValueSet:
		text, err := decisionText(v.Text)
		if err != nil {
			return SettingDecisionValue{}, fmt.Errorf("value: %w", err)
		}
		v.Text = text
		return v, nil
	}
	return SettingDecisionValue{}, errors.New("invalid value state")
}

func cleanCode(s string) bool {
	return decisionCode.MatchString(s) && redaction.Private(s) == s
}

// decisionText masks secrets and e-mail addresses in one line of text. A path
// is refused instead: masking its beginning would keep the private rest.
func decisionText(s string) (string, error) {
	if s == "" || len(s) > maxDecisionText || !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) {
		return "", errors.New("one short line of text is needed")
	}
	if decisionPath.MatchString(s) {
		return "", errors.New("text contains a path")
	}
	return redaction.Private(s), nil
}
