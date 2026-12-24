package choices

import "errors"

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
}

// NewBox returns the box over the two stores. The project's may be empty.
func NewBox(user, project Store, line Line) *Box { return &Box{user, project, line} }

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
	if c.perProject {
		data, err := b.read(b.project, c)
		if data != nil {
			return data, FromProject, nil
		}
		problem = err
	}
	data, err := b.read(b.user, c)
	if err = errors.Join(problem, err); err != nil {
		err = unread(err)
		if c.id == FileChanges { // "ask" may be what could not be read
			return write("ask"), FromDefault, err
		}
		if c.id == Permissions { // the user's own may be looser than the project's
			return b.first(c), FromDefault, err
		}
	}
	if data != nil {
		return data, FromUser, err
	}
	return b.first(c), FromDefault, err
}

// read returns nil when the level has no value, or none that fits any more.
func (b *Box) read(s Store, c control) ([]byte, error) {
	if s.Get == nil {
		return nil, nil
	}
	data, err := s.Get(c.id)
	if err != nil || !b.fits(c, data) {
		return nil, err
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
// has its own, else for the user. So what was clicked always counts. A mode for
// one engine is added to those of the others.
func (b *Box) Keep(id string, data []byte) error {
	saved, from, err := b.present(id)
	if err != nil {
		return err
	}
	if id == Permissions {
		data = merge(saved, data)
	}
	if from == FromProject {
		return put(b.project, id, data)
	}
	return put(b.user, id, data)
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
		return put(b.project, id, data)
	}
	return put(b.project, id, unset)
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
		return put(b.project, id, b.first(c))
	case FromUser:
		return put(b.user, id, unset)
	}
	return nil
}

// BackAll takes back every value of the user and of this project.
func (b *Box) BackAll() error {
	var problems []error
	for _, c := range controls {
		if c.perProject {
			problems = append(problems, b.clear(b.project, c))
		}
		problems = append(problems, b.clear(b.user, c))
	}
	if err := errors.Join(problems...); err != nil {
		return &Problem{"Not every setting could be put back to its default.", err}
	}
	return nil
}

func (b *Box) clear(s Store, c control) error {
	if data, err := b.read(s, c); data == nil {
		return err
	}
	return put(s, c.id, unset)
}

func put(s Store, id string, data []byte) error {
	if s.Put == nil {
		return unkept(errors.New("no store is connected"))
	}
	if err := s.Put(id, data); err != nil {
		return unkept(err)
	}
	return nil
}
