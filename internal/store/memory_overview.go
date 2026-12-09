package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// MemoryOverviewLimits configures the maximum items returned in bounded slices.
type MemoryOverviewLimits = viewdata.MemoryOverviewLimits

// MemoryOverview represents the aggregated state for the MARSHAL TUI Memory view.
type MemoryOverview = viewdata.MemoryOverview

// MemoryOverviewCounts contains total record count and breakdown by (kind, lifecycle).
type MemoryOverviewCounts = viewdata.MemoryOverviewCounts

// MemoryReviewQueueItem represents a candidate record awaiting review.
type MemoryReviewQueueItem = viewdata.MemoryReviewQueueItem

// MemoryRecentRecalls contains the newest retrieval receipts and total count.
type MemoryRecentRecalls = viewdata.MemoryRecentRecalls

// MemoryReceiptSummary summarizes a single memory retrieval receipt.
type MemoryReceiptSummary = viewdata.MemoryReceiptSummary

// MemoryMCPTools contains extreme MCP memory stats.
type MemoryMCPTools = viewdata.MemoryMCPTools

// MemorySnapshots contains snapshot count and the timestamp of the newest snapshot.
type MemorySnapshots = viewdata.MemorySnapshots

// MemoryOverview returns an aggregated overview of the project's memory state.
func (s *Store) MemoryOverview(ctx context.Context, projectID string, limits MemoryOverviewLimits) (MemoryOverview, error) {
	if s == nil || s.db == nil {
		return MemoryOverview{}, fmt.Errorf("store database is not configured")
	}

	queueLimit := limits.Queue
	if queueLimit <= 0 {
		queueLimit = 20
	}
	recallsLimit := limits.Recalls
	if recallsLimit <= 0 {
		recallsLimit = 20
	}

	var overview MemoryOverview
	overview.Counts.ByKindLife = make(map[string]map[string]int)

	// 1. Counts by (kind, lifecycle) from memory_records_v2
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, lifecycle, COUNT(*)
		FROM memory_records_v2
		WHERE project_id = ?
		GROUP BY kind, lifecycle
	`, projectID)
	if err != nil {
		return MemoryOverview{}, fmt.Errorf("query memory overview counts: %w", err)
	}
	defer rows.Close()

	totalRecords := 0
	for rows.Next() {
		var kind, lifecycle string
		var count int
		if err := rows.Scan(&kind, &lifecycle, &count); err != nil {
			return MemoryOverview{}, fmt.Errorf("scan memory overview counts: %w", err)
		}
		if overview.Counts.ByKindLife[kind] == nil {
			overview.Counts.ByKindLife[kind] = make(map[string]int)
		}
		overview.Counts.ByKindLife[kind][lifecycle] = count
		totalRecords += count
	}
	if err := rows.Err(); err != nil {
		return MemoryOverview{}, fmt.Errorf("iterate memory overview counts: %w", err)
	}
	overview.Counts.Total = totalRecords
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_records_v2 WHERE project_id = ? AND memory_id LIKE 'MEM-IMPORT-%' AND lifecycle = 'rejected'`, projectID).Scan(&overview.Counts.ImportedSessions); err != nil {
		return MemoryOverview{}, fmt.Errorf("count imported sessions: %w", err)
	}

	// 2. ReviewQueue: candidate records ordered by created_at DESC
	qRows, err := s.db.QueryContext(ctx, `
		SELECT m.memory_id, m.kind, m.title, m.confidence, m.authority, m.created_at, m.lifecycle, m.revision, m.content_digest, `+memoryCategorySQL+`, coalesce(json_extract(m.ext_meta_json,'$.corrects'),'')
		FROM memory_records_v2 m
		WHERE m.project_id = ? AND m.lifecycle = 'candidate'
		ORDER BY m.created_at DESC
		LIMIT ?
	`, projectID, queueLimit)
	if err != nil {
		return MemoryOverview{}, fmt.Errorf("query memory review queue: %w", err)
	}
	defer qRows.Close()

	if overview.ReviewQueue, err = scanMemoryQueueItems(qRows); err != nil {
		return MemoryOverview{}, fmt.Errorf("scan memory review queue: %w", err)
	}

	// 2b. ConfirmQueue: durable/verified agent project records that are not
	// session history, newest updated first; the owner confirms them as owner
	// memory. Task and private memory cannot be confirmed and is left out.
	awaitingWhere := `m.project_id = ? AND ` + memoryAwaitingSQL
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_records_v2 m WHERE `+awaitingWhere, projectID).Scan(&overview.AwaitingConfirmation); err != nil {
		return MemoryOverview{}, fmt.Errorf("count memory awaiting confirmation: %w", err)
	}
	cRows, err := s.db.QueryContext(ctx, `
		SELECT m.memory_id, m.kind, m.title, m.confidence, m.authority, m.created_at, m.lifecycle, m.revision, m.content_digest, `+memoryCategorySQL+`, coalesce(json_extract(m.ext_meta_json,'$.corrects'),'')
		FROM memory_records_v2 m
		WHERE `+awaitingWhere+`
		ORDER BY m.updated_at DESC, m.memory_id ASC
		LIMIT ?
	`, projectID, queueLimit)
	if err != nil {
		return MemoryOverview{}, fmt.Errorf("query memory confirm queue: %w", err)
	}
	defer cRows.Close()
	if overview.ConfirmQueue, err = scanMemoryQueueItems(cRows); err != nil {
		return MemoryOverview{}, fmt.Errorf("scan memory confirm queue: %w", err)
	}

	// 2c. Confirmed: owner-confirmed records, counted as MemoryStatusCounts
	// counts them, newest updated first, so a restart can be checked here.
	confirmedWhere := `m.project_id = ? AND ` + memoryConfirmedSQL
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_records_v2 m WHERE `+confirmedWhere, projectID).Scan(&overview.ConfirmedCount); err != nil {
		return MemoryOverview{}, fmt.Errorf("count confirmed memory: %w", err)
	}
	okRows, err := s.db.QueryContext(ctx, `
		SELECT m.memory_id, m.kind, m.title, m.confidence, m.authority, m.created_at, m.lifecycle, m.revision, m.content_digest, `+memoryCategorySQL+`, coalesce(json_extract(m.ext_meta_json,'$.corrects'),'')
		FROM memory_records_v2 m
		WHERE `+confirmedWhere+`
		ORDER BY m.updated_at DESC, m.memory_id ASC
		LIMIT ?
	`, projectID, queueLimit)
	if err != nil {
		return MemoryOverview{}, fmt.Errorf("query confirmed memory: %w", err)
	}
	defer okRows.Close()
	if overview.Confirmed, err = scanMemoryQueueItems(okRows); err != nil {
		return MemoryOverview{}, fmt.Errorf("scan confirmed memory: %w", err)
	}

	// 3. RecentRecalls: total count and up to limits.Recalls newest rows
	var totalReceipts int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM memory_retrieval_receipts
		WHERE project_id = ?
	`, projectID).Scan(&totalReceipts); err != nil {
		return MemoryOverview{}, fmt.Errorf("count memory retrieval receipts: %w", err)
	}
	overview.RecentRecalls.TotalReceipts = totalReceipts

	rcRows, err := s.db.QueryContext(ctx, `
		SELECT receipt_id, caller_id, query_digest, task_id, run_id, provider, denied_count, outcome_status, created_at
		FROM memory_retrieval_receipts
		WHERE project_id = ?
		ORDER BY created_at DESC
		LIMIT ?
	`, projectID, recallsLimit)
	if err != nil {
		return MemoryOverview{}, fmt.Errorf("query memory retrieval receipts: %w", err)
	}
	defer rcRows.Close()

	for rcRows.Next() {
		var item MemoryReceiptSummary
		var createdAtStr string
		if err := rcRows.Scan(
			&item.ReceiptID,
			&item.CallerID,
			&item.QueryDigest,
			&item.TaskID,
			&item.RunID,
			&item.Provider,
			&item.DeniedCount,
			&item.OutcomeStatus,
			&createdAtStr,
		); err != nil {
			return MemoryOverview{}, fmt.Errorf("scan memory retrieval receipt: %w", err)
		}
		if t, err := time.Parse(time.RFC3339Nano, createdAtStr); err == nil {
			item.CreatedAt = t
		} else if t, err := time.Parse(time.RFC3339, createdAtStr); err == nil {
			item.CreatedAt = t
		}
		overview.RecentRecalls.Recent = append(overview.RecentRecalls.Recent, item)
	}
	if err := rcRows.Err(); err != nil {
		return MemoryOverview{}, fmt.Errorf("iterate memory retrieval receipts: %w", err)
	}

	// 4. MCPTools: candidates and proposals counts (edition-dependent: extreme vs community)
	candCount, propCount, err := s.extremeMCPOverviewCounts(ctx, projectID)
	if err != nil {
		return MemoryOverview{}, err
	}
	overview.MCPTools.CandidatesCount = candCount
	overview.MCPTools.ProposalsCount = propCount

	// 5. Snapshots: count of memory_restore_snapshots and the newest snapshot time
	var snapCount int
	var newestSnapStr sql.NullString
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(created_at)
		FROM memory_restore_snapshots
		WHERE project_id = ?
	`, projectID).Scan(&snapCount, &newestSnapStr)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return MemoryOverview{}, fmt.Errorf("query memory restore snapshots: %w", err)
	}
	overview.Snapshots.TotalSnapshots = snapCount
	if newestSnapStr.Valid && newestSnapStr.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, newestSnapStr.String); err == nil {
			overview.Snapshots.NewestSnapshot = &t
		} else if t, err := time.Parse(time.RFC3339, newestSnapStr.String); err == nil {
			overview.Snapshots.NewestSnapshot = &t
		}
	}

	return overview, nil
}

func scanMemoryQueueItems(rows *sql.Rows) ([]MemoryReviewQueueItem, error) {
	var out []MemoryReviewQueueItem
	for rows.Next() {
		var item MemoryReviewQueueItem
		var kindStr, confStr, authStr, createdStr, lifecycle, category string
		if err := rows.Scan(&item.ID, &kindStr, &item.Title, &confStr, &authStr, &createdStr, &lifecycle, &item.Revision, &item.ContentDigest, &category, &item.Corrects); err != nil {
			return nil, err
		}
		item.Kind = model.MemoryKind(kindStr)
		item.Confidence = model.MemoryConfidence(confStr)
		item.Authority = model.MemoryAuthority(authStr)
		item.Lifecycle = model.MemoryLifecycle(lifecycle)
		item.Category = model.MemoryCategory(category)
		if createdStr != "" {
			if t, err := time.Parse(time.RFC3339Nano, createdStr); err == nil {
				item.CreatedAt = &t
			} else if t, err := time.Parse(time.RFC3339, createdStr); err == nil {
				item.CreatedAt = &t
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
