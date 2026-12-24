package earlier

import (
	"database/sql"
	"errors"

	"github.com/Zen1th53/marshal/internal/project/state/earlier/drawn"
	"github.com/Zen1th53/marshal/internal/project/state/earlier/held"
	"github.com/Zen1th53/marshal/internal/project/state/earlier/memories"
	"github.com/Zen1th53/marshal/internal/project/state/earlier/settings"
)

// Known is what the earlier Marshal knew about the project.
type Known struct {
	Memories []memories.Memory
	Map      *drawn.Map     // nil when none was accepted
	Start    settings.Start // empty when nothing was chosen
}

// Known reads it, with a plain sentence for each thing that had to be left out.
func (r Reader) Known() (Known, []string) {
	var k Known
	var notes []string
	err := readBase(r.path(stateName), func(db *sql.DB) error {
		k, notes = Known{}, nil
		part := func(note string, read func() error, tables ...string) {
			for _, table := range tables {
				if there, err := hasTable(db, table); err != nil {
					notes = append(notes, note)
					return
				} else if !there {
					return
				}
			}
			if read() != nil {
				notes = append(notes, note)
			}
		}
		part("The memories of an earlier Marshal could not all be read.", func() error {
			all, unclear, err := memories.Read(db)
			if err == nil && unclear {
				err = errors.New("a memory is empty")
			}
			k.Memories = all
			return err
		}, memories.Table)
		part("The map accepted in an earlier Marshal could not be read and was left out.", func() (err error) {
			k.Map, err = drawn.Read(db)
			return err
		}, drawn.Tables...)
		part("The model chosen in an earlier Marshal could not be read and was left out.", func() error {
			data, err := settingsOf(db)
			if err != nil || data == "" {
				return err
			}
			k.Start, err = settings.ReadStart([]byte(data))
			return err
		}, "marshal_settings")
		return nil
	})
	if err != nil && !missing(err) {
		return Known{}, []string{"The memories, the map and the settings of an earlier Marshal could not be read and were left out."}
	}
	return k, notes
}

// Running reports whether an earlier Marshal has the folder open now.
func (r Reader) Running() bool { return held.By(r.Folder) }

// Chosen is what the user had chosen for every project.
type Chosen = settings.User

// ReadUser reads what the user had chosen for every project.
func ReadUser() (Chosen, error) { return settings.ReadUser() }
