package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
)

// AppendMarshalDecision writes a run decision to the durable event stream.
func (s *Store) AppendMarshalDecision(ctx context.Context, event events.Event) (events.Event, error) {
	if event.RunID == "" || !strings.HasPrefix(string(event.Type), "marshal.") {
		return events.Event{}, events.ErrEventTypeInvalid
	}
	saved, err := s.Append(ctx, event)
	if err == nil {
		s.notifyMarshalChanged(ctx, "", event.RunID)
	}
	return saved, err
}

// MarshalDecisions returns one run's decisions in durable sequence order.
func (s *Store) MarshalDecisions(ctx context.Context, runID string) ([]events.Event, error) {
	return s.MarshalDecisionsAfter(ctx, runID, 0)
}

// MarshalDecisionsAfter returns one run's decisions with a sequence above
// after, in durable sequence order. A reader that keeps the last sequence it
// saw reads only what is new; the run and sequence index serves the query.
func (s *Store) MarshalDecisionsAfter(ctx context.Context, runID string, after events.Sequence) ([]events.Event, error) {
	if runID == "" {
		return nil, events.ErrEventDataInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.event_id, e.sequence, e.event_type, e.subject, e.task_id, e.run_id,
		e.resource_id, e.evidence_id, e.at, e.data_json, e.idempotency_key, json_extract(n.data_json, '$.detail')
		FROM structured_events e LEFT JOIN audit_events n
		ON n.event_id = json_extract(e.data_json, '$.lane_admission_notice_id') AND n.event_type = 'marshal.run_notice'
		WHERE e.run_id = ? AND e.sequence > ? AND e.event_type LIKE 'marshal.%' ORDER BY e.sequence ASC`, runID, int64(after))
	if err != nil {
		return nil, events.NewError(events.CodeEventStoreFailed, err)
	}
	defer rows.Close()
	var result []events.Event
	for rows.Next() {
		var event events.Event
		var sequence int64
		var at, data string
		var key, laneAdmissionDetail sql.NullString
		if err := rows.Scan(&event.ID, &sequence, &event.Type, &event.Subject, &event.TaskID, &event.RunID,
			&event.ResourceID, &event.EvidenceID, &at, &data, &key, &laneAdmissionDetail); err != nil {
			return nil, events.NewError(events.CodeEventStoreFailed, err)
		}
		event.Sequence = events.Sequence(sequence)
		event.IdempotencyKey = key.String
		if event.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, fmt.Errorf("parse marshal event time: %w", err)
		}
		if err := json.Unmarshal([]byte(data), &event.Data); err != nil {
			return nil, fmt.Errorf("decode marshal event data: %w", err)
		}
		if laneAdmissionDetail.String != "" {
			event.Data[LaneAdmissionNoticeDetailKey] = laneAdmissionDetail.String
		}
		result = append(result, event)
	}
	if err := rows.Err(); err != nil {
		return nil, events.NewError(events.CodeEventStoreFailed, err)
	}
	return result, nil
}

// LaneAdmissionNoticeDetailKey holds the full audit detail projected into a
// lane-admission decision when reading it for the Board.
const LaneAdmissionNoticeDetailKey = "lane_admission_detail"
