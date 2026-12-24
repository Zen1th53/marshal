package memories

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Memory is one remembered thing as the user saw it.
type Memory struct {
	ID        string // stays the same, so that it can be taken over once
	Title     string // may be empty
	Body      string
	Category  string // "decision", "requirement", "preference", "architecture", "done" or "note"
	Confirmed bool   // false: it still waited for the user's answer
	Time      time.Time
}

// Table is where they are.
const Table = "memory_records_v2"

// Read returns the memories of the project, oldest first. Those are left out
// that the user never saw as such: notes on runs, which carry the authority
// "policy", imported conversations, and what was private to one agent or user.
// So are those that were replaced or withdrawn. unclear means that a row was
// left out because it could not be understood.
func Read(db *sql.DB) (all []Memory, unclear bool, err error) {
	rows, err := db.Query(`SELECT memory_id, kind, authority, title, body, source_json, ext_meta_json, COALESCE(valid_to, ''), created_at
		FROM ` + Table + `
		WHERE lifecycle IN ('durable', 'verified') AND authority IN ('operator', 'agent')
			AND scope = 'project' AND acl_scope = '' AND superseded_by = ''
			AND memory_id NOT LIKE 'MEM-IMPORT-%'
		ORDER BY created_at, memory_id`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Memory
		var kind, authority, source, about, until, made string
		if err := rows.Scan(&m.ID, &kind, &authority, &m.Title, &m.Body, &source, &about, &until, &made); err != nil {
			return nil, false, err
		}
		var from struct {
			Kind      string `json:"kind"`
			Reference string `json:"reference"`
		}
		_ = json.Unmarshal([]byte(source), &from) // the old one also took a damaged one for empty
		if from.Kind == "external" || strings.HasPrefix(from.Reference, "external:") {
			continue
		}
		if end, err := time.Parse(time.RFC3339Nano, until); err == nil && !end.IsZero() && end.Before(time.Now()) {
			continue
		}
		if strings.TrimSpace(m.Body) == "" && strings.TrimSpace(m.Title) == "" {
			unclear = true
			continue
		}
		m.Confirmed = authority == "operator"
		m.Category = category(kind, from.Kind, about)
		m.Time, _ = time.Parse(time.RFC3339Nano, made)
		all = append(all, m)
	}
	return all, unclear, rows.Err()
}

func category(kind, source, about string) string {
	var said map[string]any
	_ = json.Unmarshal([]byte(about), &said)
	named, _ := said["category"].(string)
	switch named {
	case "decision", "requirement", "preference", "architecture", "done", "note":
		return named
	}
	switch {
	case source == "egm":
		return "architecture"
	case kind == "decision":
		return "decision"
	}
	return "note"
}
