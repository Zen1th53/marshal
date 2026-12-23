package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// Measurements are what Marshal timed itself on this computer: checks, workers
// and provider limits. They stay in the project's own state. They change no
// setting and are never permission to act.

// Limits of what a project keeps. The oldest go first.
const (
	// MaxMeasurementsPerSubject is how many are kept of one check or of one
	// provider, so a check that runs often cannot push out the others.
	MaxMeasurementsPerSubject = 100
	// MaxMeasurementsPerKind is how many are kept of one kind in total.
	MaxMeasurementsPerKind = 2000

	maxMeasuredTime = 366 * 24 * time.Hour

	measurementFormat = 1
)

// An existing table must match this statement exactly, or the project does not
// open. Put new fields in data_json, never in new columns.
const measurementSchema = `CREATE TABLE IF NOT EXISTS local_measurements (
		project_id TEXT NOT NULL,
		seq INTEGER NOT NULL,
		kind TEXT NOT NULL,
		subject TEXT NOT NULL,
		data_json TEXT NOT NULL,
		PRIMARY KEY (project_id, seq)
	);
	CREATE INDEX IF NOT EXISTS local_measurements_subject ON local_measurements(project_id, kind, subject, seq DESC);`

// MeasurementKind says what was measured.
type MeasurementKind string

const (
	MeasuredCheck  MeasurementKind = "check"
	MeasuredWorker MeasurementKind = "worker"
	MeasuredLimit  MeasurementKind = "limit"
)

// Measurement is one finished measurement. Exactly the part its kind names is
// set. No field may carry a command, its output, a path or an account.
type Measurement struct {
	Kind MeasurementKind `json:"kind"`
	// Subject is the provider, or for a check a code made from its command.
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
	Edition string    `json:"edition"` // filled in by the store

	Check  *CheckMeasurement  `json:"check,omitempty"`
	Worker *WorkerMeasurement `json:"worker,omitempty"`
	Limit  *LimitMeasurement  `json:"limit,omitempty"`
}

// CheckMeasurement is how long the command of a check ran, without preparing
// its checkout. Checks that could not run or were stopped are not measured.
type CheckMeasurement struct {
	Purpose string        `json:"purpose"`
	Ran     time.Duration `json:"ranNs"`
	// ExitZero is the command's own exit, not a verdict on the check.
	ExitZero bool `json:"exitZero"`
	// Cut says why the check was cut off (marshal.CheckCut...). Ran is then
	// only the least it would have needed.
	Cut string `json:"cut,omitempty"`
}

// WorkerMeasurement is one worker attempt. A silence can also be a tool that
// runs without printing; that is not told apart.
type WorkerMeasurement struct {
	Model string `json:"model,omitempty"`
	Mode  string `json:"mode"`
	// Finished is false for a worker that failed or was stopped.
	Finished bool `json:"finished"`
	Printed  bool `json:"printed"` // it printed something at all
	// LongestSilence ended with output; EndSilence with the attempt, so for a
	// worker that was stopped it is only a lower bound.
	LongestSilence time.Duration `json:"longestSilenceNs"`
	EndSilence     time.Duration `json:"endSilenceNs"`
	// PeakMemory is the most resident memory, in bytes, that its processes
	// held together at one of MemoryLooks looks. Unknown with no look.
	PeakMemory  uint64 `json:"peakMemoryBytes,omitempty"`
	MemoryLooks int    `json:"memoryLooks"`
}

// LimitMeasurement is the time from a provider's limit to the proof that it had
// ended, the computer's sleep included. The limit ended at most Within earlier.
type LimitMeasurement struct {
	Model  string        `json:"model,omitempty"`
	Waited time.Duration `json:"waitedNs"`
	Within time.Duration `json:"withinNs"`
	By     string        `json:"by"` // what proved it: reading or worker
}

var (
	measurementCode  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	measurementModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ()._:/@+\[\]-]{0,127}$`)
)

func (m Measurement) validate() error {
	parts := 0
	for _, part := range []struct {
		set  bool
		kind MeasurementKind
	}{{m.Check != nil, MeasuredCheck}, {m.Worker != nil, MeasuredWorker}, {m.Limit != nil, MeasuredLimit}} {
		if part.set {
			parts++
			if part.kind != m.Kind {
				return errors.New("the measured part differs from its kind")
			}
		}
	}
	name, times := "", []time.Duration(nil)
	codes := []string{m.Subject}
	switch {
	case parts != 1:
		return errors.New("one measured part is needed")
	case m.Check != nil:
		codes = append(codes, m.Check.Purpose)
		times = append(times, m.Check.Ran)
		switch m.Check.Cut {
		case "", marshal.CheckCutTimedOut, marshal.CheckCutOutputTooLarge:
		default:
			return errors.New("unknown reason for a cut check")
		}
	case m.Worker != nil:
		name = m.Worker.Model
		codes = append(codes, m.Worker.Mode)
		times = append(times, m.Worker.LongestSilence, m.Worker.EndSilence)
		if m.Worker.MemoryLooks < 0 || (m.Worker.MemoryLooks == 0) != (m.Worker.PeakMemory == 0) {
			return errors.New("memory without a look, or a look without memory")
		}
	case m.Limit != nil:
		name = m.Limit.Model
		codes = append(codes, m.Limit.By)
		times = append(times, m.Limit.Waited, m.Limit.Within)
		if m.Limit.Within > m.Limit.Waited {
			return errors.New("a limit cannot have ended before it began")
		}
	}
	for _, code := range codes {
		if !measurementCode.MatchString(code) {
			return errors.New("malformed name")
		}
	}
	if name != "" && !measurementModel.MatchString(name) {
		return errors.New("malformed model name")
	}
	for _, d := range times {
		if d < 0 || d > maxMeasuredTime {
			return errors.New("impossible time")
		}
	}
	if m.At.IsZero() {
		return errors.New("missing time")
	}
	return nil
}

type measurementRecord struct {
	Format int `json:"format"`
	Measurement
}

// RecordMeasurement keeps one measurement and drops the oldest beyond the
// limits, together or not at all.
func (s *Store) RecordMeasurement(ctx context.Context, projectID string, m Measurement) error {
	if projectID == "" {
		return fmt.Errorf("%w: missing project", model.ErrInvalid)
	}
	if err := m.validate(); err != nil {
		return fmt.Errorf("%w: measurement: %w", model.ErrInvalid, err)
	}
	m.At = m.At.UTC().Round(0)
	m.Edition = "governed"
	if marshal.ManualSafeguardsOptional {
		m.Edition = "default"
	}
	raw, err := json.Marshal(measurementRecord{Format: measurementFormat, Measurement: m})
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("record measurement: %w", err)
	}
	defer tx.Rollback()
	for _, write := range []struct {
		statement string
		args      []any
	}{
		{`INSERT INTO local_measurements(project_id, seq, kind, subject, data_json)
			VALUES(?, (SELECT coalesce(max(seq), 0)+1 FROM local_measurements WHERE project_id=?), ?, ?, ?)`,
			[]any{projectID, projectID, m.Kind, m.Subject, string(raw)}},
		{`DELETE FROM local_measurements WHERE project_id=? AND kind=? AND subject=? AND seq<=(
			SELECT seq FROM local_measurements WHERE project_id=? AND kind=? AND subject=? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
			[]any{projectID, m.Kind, m.Subject, projectID, m.Kind, m.Subject, MaxMeasurementsPerSubject}},
		{`DELETE FROM local_measurements WHERE project_id=? AND kind=? AND seq<=(
			SELECT seq FROM local_measurements WHERE project_id=? AND kind=? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
			[]any{projectID, m.Kind, projectID, m.Kind, MaxMeasurementsPerKind}},
	} {
		if _, err := tx.ExecContext(ctx, write.statement, write.args...); err != nil {
			return fmt.Errorf("record measurement: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("record measurement: %w", err)
	}
	return nil
}

// Measurements returns the kept measurements of a kind, newest first; an empty
// subject means all of them. Those a newer Marshal wrote in another format are
// left out. No measurement means unknown, never zero.
func (s *Store) Measurements(ctx context.Context, projectID string, kind MeasurementKind, subject string) ([]Measurement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data_json FROM local_measurements
		WHERE project_id=? AND kind=? AND (?='' OR subject=?) ORDER BY seq DESC LIMIT ?`, projectID, kind, subject, subject, MaxMeasurementsPerKind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Measurement{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		// The format comes first: a newer record may not fit the fields.
		var header struct {
			Format int `json:"format"`
		}
		if err := json.Unmarshal([]byte(raw), &header); err != nil {
			return nil, fmt.Errorf("read measurement: %w", err)
		}
		if header.Format > measurementFormat {
			continue
		}
		var record measurementRecord
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return nil, fmt.Errorf("read measurement: %w", err)
		}
		out = append(out, record.Measurement)
	}
	return out, rows.Err()
}
