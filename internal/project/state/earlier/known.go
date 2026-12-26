package earlier

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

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
	Work     settings.Work
	Leads    string // the engine that the Marshal itself ran on
	// Memory and Notices are "off" when they were switched off here, else "".
	Memory, Notices string
	Unread          bool // some of the settings are there and could not be read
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
		part(settingsLeftOut, func() error {
			data, err := settingsOf(db)
			if err != nil || data == "" {
				return err
			}
			start, err := settings.ReadStart([]byte(data))
			if err != nil {
				return err
			}
			work, err := settings.ReadWork([]byte(data))
			if err == nil {
				k.Start, k.Work = start, work
			}
			return err
		}, "marshal_settings")
		return nil
	})
	if err != nil && !missing(err) {
		k, notes = Known{}, []string{"The memories, the map and the settings of an earlier Marshal could not be read and were left out."}
		k.Unread = true
	}
	k.Unread = k.Unread || slices.Contains(notes, settingsLeftOut)
	for _, one := range []struct {
		file, key string
		to        *string
	}{{"inject-channel", "memory-channel", &k.Memory}, {"notify", "notifications", &k.Notices}} {
		value, err := settings.ReadOne(r.path(one.file), one.key)
		if err != nil {
			k.Unread = true
			notes = append(notes, "A setting of this project from an earlier Marshal could not be read and was left out.")
		} else if value == "off" {
			*one.to = value
		}
	}
	for _, name := range []string{"marshal-provider", "default-provider"} { // the second is from older versions
		// OpenCode could be the default, but never the Marshal. A file that cannot be read
		// is as none: this is only a hint.
		if engine, err := settings.ReadOne(r.path(name), ""); err == nil && engine != "" && engine != "opencode" {
			k.Leads = engine
			break
		}
	}
	return k, notes
}

const settingsLeftOut = "The settings of this project from an earlier Marshal could not be read and were left out."

// Runs tells now, and again after each change, whether one has it open.
func (r Reader) Runs(ctx context.Context, every time.Duration) <-chan bool {
	return held.Changes(ctx, r.Folder, every)
}

// Chosen is what the user had chosen for every project.
type Chosen = settings.User

// ReadUser reads what the user had chosen for every project.
func ReadUser() (Chosen, error) { return settings.ReadUser() }

// Heat is what the user had chosen about a hot computer.
type Heat = settings.Heat

// ReadHeat reads what the user had chosen about a hot computer.
func ReadHeat() (Heat, error) { return settings.ReadHeat() }
