package earlier

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const fromOpenCode = "opencode"

// openCode reads the conversations held in this folder, or only the one with
// this id. OpenCode has one SQLite file for all projects.
func (r Reader) openCode(st saved, only string) (list []source, turns map[string][]Turn, refused bool, err error) {
	path := strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_DB"))
	if path == "" {
		data := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
		if data == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, nil, false, err
			}
			data = filepath.Join(home, ".local", "share")
		}
		path = filepath.Join(data, "opencode", "opencode.db")
	}
	if !holds(path) {
		return nil, nil, false, nil
	}
	if st.refused(path) || r.exact && !r.outside(path) {
		return nil, nil, true, nil
	}
	until := r.lastUsed()
	err = readBase(path, func(db *sql.DB) error {
		list, turns = nil, map[string][]Turn{}
		// A helper's conversation belongs to another one, where this is told.
		var parents int
		if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('session') WHERE name = 'parent_id'").Scan(&parents); err != nil {
			return err
		}
		which := "SELECT id, directory, COALESCE(time_updated, 0) FROM session"
		if parents > 0 {
			which += " WHERE COALESCE(parent_id, '') = ''"
		}
		var here []source
		if err := each(db, func(scan func(...any) error) error {
			var s source
			var folder sql.NullString
			var at int64
			if err := scan(&s.session, &folder, &at); err != nil {
				return err
			}
			if r.heldHere(folder.String) && (only == "" || only == s.session) {
				s.ID, s.Time = fromOpenCode+"/"+s.session, time.UnixMilli(at).UTC()
				here = append(here, s)
			}
			return nil
		}, which); err != nil {
			return err
		}
		for _, s := range here {
			said, err := openCodeSaid(db, s.session)
			if err != nil {
				return err
			}
			if len(said) == 0 || said[0].Time.After(until) || ofMarshal(firstAsked(said)) {
				continue
			}
			s.Title, s.began = title(cmp.Or(firstAsked(said), said[0].Text)), said[0].Time
			list, turns[s.session] = append(list, s), said
		}
		return nil
	})
	return list, turns, false, err
}

func openCodeSaid(db *sql.DB, session string) ([]Turn, error) {
	var turns []Turn
	err := each(db, func(scan func(...any) error) error {
		var at int64
		var message, part []byte
		if err := scan(&at, &message, &part); err != nil {
			return err
		}
		var m struct {
			Role string `json:"role"`
		}
		var p struct {
			piece
			Synthetic bool `json:"synthetic"` // put there by OpenCode
		}
		if json.Unmarshal(message, &m) != nil || json.Unmarshal(part, &p) != nil {
			return nil
		}
		if p.Type != "text" || p.Synthetic || strings.TrimSpace(p.Text) == "" ||
			m.Role != Assistant && (m.Role != User || !written(p.Text)) {
			return nil
		}
		turns = append(turns, Turn{Speaker: m.Role, Text: p.Text, Time: time.UnixMilli(at).UTC()})
		return nil
	}, `SELECT COALESCE(m.time_created, 0), m.data, p.data FROM message m JOIN part p ON p.message_id = m.id
		WHERE m.session_id = ? ORDER BY m.time_created, m.id, p.time_created, p.id`, session)
	return turns, err
}
