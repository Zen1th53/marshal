package earlier

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// agyFiles: Antigravity has a SQLite file for each conversation, and one beside
// them that says in which folder each was held.
func agyFiles(r Reader, dir string, st saved) ([]string, error) {
	list := filepath.Join(filepath.Dir(dir), "conversation_summaries.db")
	files, err := filesIn(dir, ".db")
	if err != nil || len(files) == 0 {
		return nil, err
	}
	if st.refused(list) || r.exact && !r.outside(list) {
		return nil, errRefused
	}
	here := map[string]bool{}
	err = readBase(list, func(db *sql.DB) error {
		return each(db, func(scan func(...any) error) error {
			var id string
			var folders sql.NullString
			if err := scan(&id, &folders); err != nil {
				return err
			}
			var uris []string
			if json.Unmarshal([]byte(folders.String), &uris) != nil {
				uris = []string{folders.String}
			}
			here[id] = slices.ContainsFunc(uris, func(uri string) bool {
				if u, err := url.Parse(uri); err == nil && u.Scheme == "file" {
					uri = u.Path
				}
				return r.heldHere(uri)
			})
			return nil
		}, "SELECT conversation_id, workspace_uris FROM conversation_summaries")
	})
	return slices.DeleteFunc(files, func(file string) bool { return !here[nameOf(file)] }), err
}

// readAgy reads the steps of a conversation. Each is a protobuf message without
// a published description; these are the fields seen to hold what was said:
// 19.2 of a step of type 14 is the user's text, 20.1 of type 15 the answer, and
// 1.1 and 1.2 of the metadata are the time.
func readAgy(r Reader, file string, _ bool) (history, error) {
	var h history
	err := readBase(file, func(db *sql.DB) error {
		h = history{session: nameOf(file), folder: r.Folder}
		return each(db, func(scan func(...any) error) error {
			var kind int
			var about, said []byte
			if err := scan(&kind, &about, &said); err != nil {
				return err
			}
			t := Turn{Speaker: User}
			at := []int{19, 2}
			if kind == 15 {
				t.Speaker, at = Assistant, []int{20, 1}
			}
			text, ok := field(said, at...)
			if !ok {
				h.unclear = true
				return nil
			}
			if t.Text = string(text.bytes); strings.TrimSpace(t.Text) == "" || t.Speaker == User && !written(t.Text) {
				return nil
			}
			if seconds, _ := field(about, 1, 1); seconds.number != 0 {
				nanos, _ := field(about, 1, 2)
				t.Time = time.Unix(int64(seconds.number), int64(nanos.number)).UTC()
			}
			h.turns = append(h.turns, t)
			return nil
		}, "SELECT step_type, metadata, step_payload FROM steps WHERE step_type IN (14, 15) ORDER BY idx")
	})
	for _, t := range h.turns {
		if t.Speaker == User && ofMarshal(t.Text) {
			h.turns = nil
			break
		}
	}
	return h, err
}

type value struct {
	bytes  []byte
	number uint64
}

// field follows field numbers into a protobuf message and returns the first
// value there, an empty one when there is none. It is false for bytes that are
// no such message.
func field(data []byte, path ...int) (value, bool) {
	found, seen := value{}, false
	for i := 0; i < len(data); {
		key, n := varint(data[i:])
		if i += n; n == 0 || key>>3 == 0 {
			return value{}, false
		}
		var v value
		size := 0
		switch key & 7 {
		case 0:
			if v.number, size = varint(data[i:]); size == 0 {
				return value{}, false
			}
		case 1:
			size = 8
		case 5:
			size = 4
		case 2:
			length, n := varint(data[i:])
			if n == 0 || length > uint64(len(data)-i-n) {
				return value{}, false
			}
			i += n
			size = int(length)
			v.bytes = data[i : i+size]
		default:
			return value{}, false
		}
		if i += size; i > len(data) {
			return value{}, false
		}
		if !seen && key>>3 == uint64(path[0]) {
			found, seen = v, true
		}
	}
	if len(path) == 1 || !seen {
		return found, true
	}
	return field(found.bytes, path[1:]...)
}

func varint(data []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(data) && i < 10; i++ {
		v |= uint64(data[i]&0x7f) << (7 * i)
		if data[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}
