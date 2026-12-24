package earlier

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

// The journal of the last builds before this Marshal, which kept whole
// conversations beside the state file.
const (
	journalName  = "host-journal.db"
	journalMark  = 0x4d484a31 // the application id in the file
	journalForm  = 1
	journalIndex = "marshal.conversations" // the entry that lists the others

	fromJournal = "journal"
)

// source is a conversation with what is needed to know it again elsewhere.
type source struct {
	Conversation
	session string    // the engine's own id of it
	began   time.Time // the first thing said
}

func (r Reader) readJournal(do func(*sql.DB) error) error {
	return readBase(r.path(journalName), func(db *sql.DB) error {
		var mark, form int64
		if err := db.QueryRow("PRAGMA application_id").Scan(&mark); err != nil {
			return err
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&form); err != nil {
			return err
		}
		if mark != journalMark || form != journalForm {
			return errors.New("the journal has an unknown form")
		}
		return do(db)
	})
}

// left is what stays of records that were removed to make room.
type left struct {
	Title string    `json:"title"`
	Last  time.Time `json:"last"`
	Notes []struct {
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	} `json:"notes"`
}

func readLeft(db *sql.DB, session string) (l left, clear bool, err error) {
	var data []byte
	err = db.QueryRow("SELECT snapshot FROM sessions WHERE session = ?", session).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || err == nil && len(data) == 0 {
		return left{}, true, nil
	}
	if err != nil {
		return left{}, false, err
	}
	if json.Unmarshal(data, &l) != nil {
		return left{}, false, nil
	}
	return l, true, nil
}

type listed struct {
	ID      string `json:"id"`
	Session string `json:"provider_session"`
	Title   string `json:"title"`
	Role    string `json:"role"`
}

// journal lists the conversations in which something was said. unclear means
// that an entry was left out.
func (r Reader) journal() (list []source, unclear bool, err error) {
	err = r.readJournal(func(db *sql.DB) error {
		list, unclear = nil, false
		var order []string
		known := map[string]listed{}
		names := map[string]string{}
		learn := func(kind, id string, payload []byte) {
			switch kind {
			case "conversation": // the newest one counts
				var c listed
				if json.Unmarshal(payload, &c) != nil || c.ID == "" {
					unclear = true
					return
				}
				if _, ok := known[c.ID]; !ok {
					order = append(order, c.ID)
				}
				known[c.ID] = c
			case "conversation.name":
				names[id] = string(payload)
			}
		}
		index, clear, err := readLeft(db, journalIndex)
		if err != nil {
			return err
		}
		unclear = !clear
		for _, n := range index.Notes {
			learn(n.Kind, "", n.Payload)
		}
		if err := each(db, func(scan func(...any) error) error {
			var kind, id string
			var payload []byte
			if err := scan(&kind, &id, &payload); err != nil {
				return err
			}
			learn(kind, id, payload)
			return nil
		}, "SELECT kind, turn, payload FROM records WHERE session = ? ORDER BY seq", journalIndex); err != nil {
			return err
		}
		for _, id := range order {
			c := known[id]
			if c.Role == "worker" {
				continue // the work on a task, not a conversation
			}
			turns, _, err := journalSaid(db, id)
			if err != nil {
				return err
			}
			if len(turns) == 0 {
				continue
			}
			rest, _, err := readLeft(db, id) // only for a title
			if err != nil {
				return err
			}
			list = append(list, source{
				Conversation: Conversation{
					ID:    fromJournal + "/" + id,
					Title: title(cmp.Or(names[id], c.Title, rest.Title, firstAsked(turns), turns[0].Text)),
					Time:  turns[len(turns)-1].Time,
				},
				session: c.Session, began: turns[0].Time,
			})
		}
		return nil
	})
	if missing(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return list, unclear, nil
}

func (r Reader) journalTurns(id string) ([]Turn, []string, error) {
	var turns []Turn
	var notes []string
	err := r.readJournal(func(db *sql.DB) error {
		notes = nil
		var unclear bool
		var err error
		if turns, unclear, err = journalSaid(db, id); err != nil {
			return err
		}
		if unclear {
			notes = append(notes, someLeftOut)
		}
		var cut int64
		err = db.QueryRow("SELECT cut FROM sessions WHERE session = ?", id).Scan(&cut)
		if cut > 0 {
			notes = append(notes, "The older part of an earlier conversation was removed by the earlier Marshal and is not shown.")
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err == nil && len(turns) == 0 {
		err = ErrGone
	}
	return turns, notes, err
}

const someLeftOut = "A part of an earlier conversation could not be read and was left out."

// journalSaid returns the texts of one conversation. An answer is stored in
// pieces, then sometimes once more as a whole, which replaces the pieces.
func journalSaid(db *sql.DB, id string) (turns []Turn, unclear bool, err error) {
	if there, err := hasTable(db, "transcript"); err != nil || !there {
		return nil, false, err
	}
	asked := map[string]bool{}
	open := map[[2]string]int{} // an answer that still gets pieces: its place in turns
	err = each(db, func(scan func(...any) error) error {
		var at int64
		var payload []byte
		if err := scan(&at, &payload); err != nil {
			return err
		}
		var p struct {
			Turn    string     `json:"turn"`
			State   string     `json:"state"`
			Carried bool       `json:"carried"`
			At      *time.Time `json:"at"`
			Event   string     `json:"event"`
			Message string     `json:"message"`
			Text    string     `json:"text"`
		}
		if json.Unmarshal(payload, &p) != nil {
			unclear = true
			return nil
		}
		if p.Carried || p.Text == "" { // carried: repeated from another conversation of the list
			return nil
		}
		said := Turn{Text: p.Text, Time: time.Unix(0, at).UTC()}
		if p.At != nil {
			said.Time = p.At.UTC()
		}
		key := [2]string{p.Turn, p.Message}
		place, more := open[key]
		switch {
		case p.State != "": // repeated with each state of the turn
			if asked[p.Turn] {
				return nil
			}
			asked[p.Turn], said.Speaker = true, User
			turns = append(turns, said)
		case p.Event == "text_delta" && more:
			turns[place].Text += p.Text
		case p.Event == "text" && more:
			turns[place].Text = p.Text
			delete(open, key)
		case p.Event == "text_delta" || p.Event == "text":
			if said.Speaker = Assistant; p.Event == "text_delta" {
				open[key] = len(turns)
			}
			turns = append(turns, said)
		}
		return nil
	}, `SELECT r.at, r.payload FROM transcript t JOIN records r ON r.session = t.session AND r.seq = t.seq
		WHERE t.session = ? ORDER BY t.transcript_seq`, id)
	return turns, unclear, err
}

// The last messages of the Marshal's chat, shortened, which versions 1.0 kept
// for the next chat. They stand in when nothing else is left.
const (
	tailName = "marshal-chat-tail.json"
	fromTail = "last"
)

func (r Reader) tail() (Conversation, []Turn, error) {
	path := r.path(tailName)
	data, err := os.ReadFile(path)
	if missing(err) {
		return Conversation{}, nil, nil
	}
	if err != nil {
		return Conversation{}, nil, err
	}
	var kept struct {
		Messages []struct {
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &kept); err != nil {
		return Conversation{}, nil, err
	}
	var turns []Turn
	for _, m := range kept.Messages {
		who := map[string]string{"owner": User, "marshal": Assistant}[m.Role]
		if who != "" && strings.TrimSpace(m.Text) != "" {
			turns = append(turns, Turn{Speaker: who, Text: m.Text})
		}
	}
	c := Conversation{ID: fromTail, Title: "The last messages with the earlier Marshal"}
	if info, err := os.Stat(path); err == nil {
		c.Time = info.ModTime().UTC()
	}
	return c, turns, nil
}
