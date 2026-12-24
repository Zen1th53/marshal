package drawn

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Map is the accepted map as it was, without a change for what a map is today.
type Map struct {
	Purpose  string // what the project is for, in the words that were accepted
	Revision int64
	Accepted time.Time
	Parts    []Part
	Lines    []Line
	Rules    []string // what must stay true, and what must not be done
}

// Part is a piece of the project.
type Part struct {
	ID     string
	Does   string
	Parent string // "" for a part that lies in no other
	// Paths are relative to the project's folder: a file, a folder with all that
	// is in it, or "folder/*" for only the files directly in the folder.
	Paths []string
}

// Line says that one part uses another.
type Line struct {
	From, To string
	Label    string // may be empty
	Stated   bool   // somebody said so; it was not read from the code
	Planned  bool   // it was not in the code yet
}

// Tables are where it is.
var Tables = []string{"extreme_project_contract_active", "extreme_project_contract_revisions"}

type connection struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Carries string `json:"carries"`
	Kind    string `json:"kind"`
}

type contract struct {
	Purpose    string `json:"purpose"`
	Components []struct {
		ID             string   `json:"id"`
		Responsibility string   `json:"responsibility"`
		Paths          []string `json:"paths"`
		Dependencies   []string `json:"dependencies"`
		Planned        []string `json:"planned_dependencies"`
		Parent         string   `json:"parent"`
		Removed        bool     `json:"removed"`
	} `json:"components"`
	Connections []connection `json:"connections"`
	Invariants  []string     `json:"invariants"`
	Prohibited  []string     `json:"prohibited_changes"`
}

// Read returns the map that counted last, or nil when none was ever accepted.
func Read(db *sql.DB) (*Map, error) {
	var data, made string
	m := &Map{}
	err := db.QueryRow(`SELECT r.contract_json, r.revision, r.created_at
		FROM extreme_project_contract_active a JOIN extreme_project_contract_revisions r
			ON r.project_id = a.project_id AND r.contract_id = a.contract_id AND r.revision = a.revision AND r.digest = a.digest
		WHERE a.bootstrap_state = 'accepted' ORDER BY r.created_at DESC LIMIT 1`).Scan(&data, &m.Revision, &made)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c contract
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return nil, err
	}
	m.Accepted, _ = time.Parse(time.RFC3339Nano, made)
	m.Purpose, m.Rules = c.Purpose, slices.Concat(c.Invariants, c.Prohibited)
	there := map[string]bool{}
	for _, p := range c.Components {
		if !p.Removed {
			there[p.ID] = true
			m.Parts = append(m.Parts, Part{ID: p.ID, Does: p.Responsibility, Parent: p.Parent, Paths: p.Paths})
		}
	}
	m.Lines = c.lines(there)
	if len(m.Parts) == 0 {
		return nil, nil
	}
	return m, nil
}

// lines are those that the old map drew, one from a part to another.
func (c contract) lines(there map[string]bool) []Line {
	type ends struct{ from, to string }
	drawn := map[ends]Line{}
	for _, p := range c.Components {
		for _, to := range p.Planned {
			drawn[ends{p.ID, to}] = Line{Planned: true}
		}
		for _, to := range p.Dependencies {
			drawn[ends{p.ID, to}] = Line{}
		}
	}
	for _, l := range c.Connections {
		at := ends{l.From, l.To}
		line, known := drawn[at]
		if l.Kind == "import" {
			// It only describes a dependency, and what somebody said goes first.
			if !known || line.Label != "" {
				continue
			}
		} else {
			line.Stated = !known
		}
		line.Label = l.Carries
		drawn[at] = line
	}
	var lines []Line
	for at, l := range drawn {
		if there[at.from] && there[at.to] && at.from != at.to {
			l.From, l.To = at.from, at.to
			lines = append(lines, l)
		}
	}
	slices.SortFunc(lines, func(a, b Line) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
	return lines
}
