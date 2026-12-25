package choices

import (
	"encoding/json"
	"errors"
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
	// Wrote is told of every record that was written: what it was before, nil for
	// none, and what it is now. It may be nil.
	Wrote func(inProject bool, id string, before, after []byte)
}

// NewBox returns the box over the two stores. The project's may be empty.
func NewBox(user, project Store, line Line) *Box {
	return &Box{user: user, project: project, line: line}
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
	data, from, _, err := b.look(id)
	return data, from, err
}

// look is Value. damaged says that a record that could count was read but holds no
// value at all; that is no error, so that a click can still replace it.
func (b *Box) look(id string) (value []byte, from From, damaged bool, problem error) {
	c, ok := find(id)
	if !ok {
		return nil, FromDefault, false, refuse("Marshal does not have this setting.")
	}
	if c.perProject || c.projectOnly {
		data, broken, err := b.read(b.project, c)
		if data != nil {
			return data, FromProject, false, nil
		}
		damaged, problem = broken, err
	}
	var data []byte
	var err error
	if !c.projectOnly {
		var broken bool
		data, broken, err = b.read(b.user, c)
		damaged = damaged || broken
	}
	if err = errors.Join(problem, err); err != nil {
		err = unread(err)
		if c.unread != "" {
			return write(c.unread), FromDefault, damaged, err
		}
		if c.own != nil && c.own.strict {
			return b.first(c), FromDefault, damaged, err
		}
	}
	if data != nil {
		return data, FromUser, damaged, err
	}
	return b.first(c), FromDefault, damaged, err
}

// read returns nil when the level has no value, or none that fits any more.
func (b *Box) read(s Store, c control) (value []byte, damaged bool, err error) {
	if s.Get == nil {
		return nil, false, nil
	}
	data, err := s.Get(c.id)
	if err != nil || !b.fits(c, data) {
		return nil, err == nil && data != nil && !json.Valid(data), err
	}
	return data, false, nil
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
	c, _ := find(id)
	if c.own != nil && c.own.merge != nil {
		data = c.own.merge(saved, data)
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
	if c, _ := find(id); !c.perProject {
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
	if data, damaged, err := b.read(b.level(inProject), c); data == nil && !damaged {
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
	var before []byte
	if s.Get != nil {
		before, _ = s.Get(id) // only for the history
	}
	if err := s.Put(id, data); err != nil {
		return unkept(err)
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
