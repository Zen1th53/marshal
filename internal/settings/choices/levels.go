package choices

import (
	"bytes"
	"errors"
	"fmt"
	"hash/maphash"
	"strings"
)

// Store keeps the records of one level. Get returns nothing, and no error, when
// there is no record.
type Store struct {
	Get func(name string) ([]byte, error)
	Put func(name string, data []byte) error
}

// Line is what this node must know of the status line, whose value it only keeps.
type Line struct {
	Default []byte
	Fits    func([]byte) bool
	Words   func([]byte) string
}

// From says where a value comes from.
type From string

const (
	FromDefault From = "default"
	FromUser    From = "user"
	FromProject From = "project"
)

// Box keeps the values, each in its own record, so that two running Marshals do
// not overwrite each other's settings. A project's value wins over the user's.
// Box is not safe for several goroutines.
type Box struct {
	user, project Store
	line          Line
	seed          maphash.Seed
	// Wrote is told of every record that was written: what it was before, nil for
	// none, and what it is now. It may be nil.
	Wrote func(inProject bool, id string, before, after []byte)
}

// NewBox returns the box over the two stores. The project's may be empty.
func NewBox(user, project Store, line Line) *Box {
	return &Box{user: user, project: project, line: line, seed: maphash.MakeSeed()}
}

// unset is the record of a value that was taken back.
var unset = []byte("null")

// Problem is one plain sentence for the user, with the cause for a log.
type Problem struct {
	Sentence string
	Cause    error
}

func (p *Problem) Error() string { return p.Sentence }
func (p *Problem) Unwrap() error { return p.Cause }

func refuse(sentence string) error { return &Problem{Sentence: sentence} }

func unread(cause error) error {
	return &Problem{"Some settings could not be read, so safe values are used for them.", cause}
}

func unkept(cause error) error {
	return &Problem{"This setting could not be saved, so it was not changed.", cause}
}

// Value returns the value that counts and where it comes from. It is usable also
// when there is an error.
func (b *Box) Value(id string) ([]byte, From, error) {
	c, ok := find(id)
	if !ok {
		return nil, FromDefault, refuse("Marshal does not have this setting.")
	}
	var problem error
	if c.perProject || c.projectOnly {
		data, err := b.read(b.project, c)
		if data != nil {
			return data, FromProject, nil
		}
		problem = err
	}
	var data []byte
	var err error
	if !c.projectOnly {
		data, err = b.read(b.user, c)
	}
	if err = errors.Join(problem, err); err != nil {
		err = unread(err)
		if c.unread != "" {
			return write(c.unread), FromDefault, err
		}
		if c.own != nil && c.own.strict {
			return b.first(c), FromDefault, err
		}
	}
	if data != nil {
		return data, FromUser, err
	}
	return b.first(c), FromDefault, err
}

// Only an absent record or an explicit reset can be replaced as an empty value.
func (b *Box) read(s Store, c control) ([]byte, error) {
	if s.Get == nil {
		return nil, nil
	}
	data, err := s.Get(c.id)
	if err != nil || data == nil || bytes.Equal(bytes.TrimSpace(data), unset) {
		return nil, err
	}
	if !b.fits(c, data) {
		return nil, refuse("Marshal does not recognize this saved setting.")
	}
	return data, nil
}

// present is Value for a change, which must not build on a value that could not
// be read.
func (b *Box) present(id string) ([]byte, From, error) {
	data, from, err := b.Value(id)
	if _, ok := find(id); ok && err != nil {
		err = unkept(err)
	}
	return data, from, err
}

// Keep saves a value where the present one comes from: in the project when it
// has its own, else for the user. So what was clicked always counts. What was
// picked for one engine is added to what the others have.
func (b *Box) Keep(id string, data []byte) error {
	saved, from, err := b.present(id)
	if err != nil {
		return err
	}
	return b.keep(id, data, saved, from)
}

func (b *Box) keep(id string, data, saved []byte, from From) error {
	c, _ := find(id)
	if c.own != nil && c.own.merge != nil {
		data = c.own.merge(saved, data)
		if data == nil {
			return refuse(notNow)
		}
	}
	if c.projectOnly && b.project.Put == nil {
		return refuse("No project is open.")
	}
	return b.put(from == FromProject || c.projectOnly, id, data)
}

// Here gives the project its own value, at first the present one, or takes it away.
func (b *Box) Here(id string, own bool) error {
	data, from, err := b.present(id)
	if err != nil {
		return err
	}
	c, _ := find(id)
	if !c.perProject {
		return refuse("This setting is the same in all projects.")
	}
	if b.project.Put == nil {
		return refuse("No project is open.")
	}
	switch {
	case own == (from == FromProject):
		return nil
	case own:
		return b.put(true, id, data)
	}
	if _, err := b.read(b.user, c); err != nil {
		return refuse("Marshal could not read your setting for all projects, so this project kept its own.")
	}
	return b.put(true, id, unset)
}

// Back makes the default count again. The user's value for other projects stays
// when this project has its own.
func (b *Box) Back(id string) error {
	_, from, err := b.present(id)
	if err != nil {
		return err
	}
	switch from {
	case FromProject:
		c, _ := find(id)
		return b.put(true, id, b.first(c))
	case FromUser:
		return b.put(false, id, unset)
	}
	return nil
}

// BackAll takes back every value of the user and of this project.
func (b *Box) BackAll() error {
	var problems []error
	for _, c := range controls {
		if c.perProject || c.projectOnly {
			problems = append(problems, b.clear(true, c))
		}
		if !c.projectOnly {
			problems = append(problems, b.clear(false, c))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return &Problem{"Not every setting could be put back to its default.", err}
	}
	return nil
}

func (b *Box) clear(inProject bool, c control) error {
	if data, err := b.read(b.level(inProject), c); data == nil {
		return err
	}
	return b.put(inProject, c.id, unset)
}

func (b *Box) level(inProject bool) Store {
	if inProject {
		return b.project
	}
	return b.user
}

// put writes a record and tells Wrote.
func (b *Box) put(inProject bool, id string, data []byte) error {
	s := b.level(inProject)
	if s.Put == nil {
		return unkept(errors.New("no store is connected"))
	}
	if s.Get == nil {
		return refuse("Marshal cannot check the saved setting, so it was left alone.")
	}
	c, _ := find(id)
	if !bytes.Equal(data, unset) && !b.fits(c, data) {
		return refuse("This choice cannot be saved.")
	}
	before, err := s.Get(id)
	if err != nil || before != nil && !bytes.Equal(bytes.TrimSpace(before), unset) && !b.fits(c, before) {
		return unkept(err)
	}

	return b.save(inProject, id, before, data)
}

func (b *Box) save(inProject bool, id string, before, data []byte) error {
	s := b.level(inProject)
	if err := s.Put(id, data); err != nil {
		return &Problem{"Marshal could not confirm that this setting was saved.", err}
	}
	if b.Wrote != nil {
		b.Wrote(inProject, id, before, data)
	}
	return nil
}

// Take saves a value of an earlier Marshal, unless something was ever set here,
// for this level or for all projects, also if it was taken back since. It reports
// whether it was taken.
func (b *Box) Take(inProject bool, id string, data []byte) (bool, error) {
	c, ok := find(id)
	if !ok || !b.fits(c, data) {
		return false, nil
	}
	if fresh, err := b.Fresh(inProject, id); !fresh {
		return false, err
	}
	return true, b.put(inProject, id, data)
}

// Fresh reports whether nothing was ever set here, for this level or for all projects.
func (b *Box) Fresh(inProject bool, id string) (bool, error) {
	for _, s := range []Store{b.user, b.level(inProject)} {
		if s.Get == nil {
			continue
		}
		there, err := s.Get(id)
		if err != nil {
			return false, unkept(err)
		}
		if there != nil {
			return false, nil
		}
	}
	return true, nil
}

// KeepAfter checks what changed while a choice was being looked up. A change
// to another engine can be merged without undoing the newer choice.
func (b *Box) KeepAfter(id string, data, before []byte, level From) error {
	now, from, err := b.present(id)
	if err != nil {
		return err
	}
	stale := refuse("This setting changed. Please choose again.")
	if (from == FromProject) != (level == FromProject) && id != TestCommand {
		return stale
	}
	if bytes.Equal(before, now) || bytes.Equal(data, now) {
		return b.keep(id, data, now, from)
	}
	switch id {
	case Accounts, WorkersOfEngine:
		previous, current := ReadEach(before), ReadEach(now)
		for engine, value := range ReadEach(data) {
			if previous[engine] != current[engine] && current[engine] != value {
				return stale
			}
		}
	case Permissions:
		previous, current := ReadAllowed(before), ReadAllowed(now)
		for engine, value := range ReadAllowed(data) {
			if previous[engine] != current[engine] && current[engine] != value {
				return stale
			}
		}
	case Workers:
		previous, current, pick := ReadWorkers(before), ReadWorkers(now), ReadWorkers(data)
		engine := pick.Engine
		if previous.Of[engine] != current.Of[engine] && pick.Of[engine] != current.Of[engine] {
			return stale
		}
		if previous.Engine != current.Engine && engine != current.Engine {
			// Two simultaneous model choices for different engines can both
			// survive. Keep the newly selected engine in front.
			if pick.Of[engine].Model == "" || current.Of[current.Engine] == previous.Of[current.Engine] {
				return stale
			}
			pick.Engine, pick.EngineName = current.Engine, current.EngineName
			data = write(pick)
		}
	case Heat: // A click changes only its own part.
	default:
		return stale
	}
	return b.keep(id, data, now, from)
}

// ReplacePrefix identifies a click that discards an unrecognized record.
const ReplacePrefix = "replace/"

// A project choice can hide an unknown user setting. Give that repair
// its own row so the project choice remains available.
const userRow = "user/"

type replacement struct {
	row, option string
	project     bool
	before      []byte
}

// Tie each offer to this connection, setting, level and saved bytes.
func (b *Box) replacement(c control) (replacement, error) {
	row := c.id
	for _, project := range []bool{true, false} {
		if (project && !c.perProject && !c.projectOnly) || (!project && c.projectOnly) {
			continue
		}
		s := b.level(project)
		if s.Get == nil {
			continue
		}
		data, err := s.Get(c.id)
		if err != nil {
			return replacement{}, unkept(err)
		}
		if data == nil || bytes.Equal(bytes.TrimSpace(data), unset) {
			continue
		}
		if b.fits(c, data) {
			row = userRow + c.id
			continue
		}
		if s.Put == nil {
			break
		}
		option := fmt.Sprintf("%s%s/%t/%x", ReplacePrefix, row, project, maphash.Bytes(b.seed, data))
		return replacement{row, option, project, data}, nil
	}
	return replacement{}, nil
}

// Replace restores the default only for the unknown value the user saw.
func (b *Box) Replace(row, option string) error {
	c, ok := find(strings.TrimPrefix(row, userRow))
	if !ok {
		return refuse("Marshal does not have this setting.")
	}
	r, err := b.replacement(c)
	if err != nil {
		return err
	}
	if r.row != row || r.option != option {
		return refuse("This setting changed. Please choose again.")
	}
	data := unset
	if r.project && c.perProject {
		data = b.first(c)
	}
	return b.save(r.project, c.id, r.before, data)
}
