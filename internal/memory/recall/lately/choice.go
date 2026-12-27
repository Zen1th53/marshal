package lately

import (
	"encoding/json"
	"errors"
	"slices"
)

// Hidden says that one engine is not told what another one did. No reader means
// that nobody is told.
type Hidden struct {
	Reader string `json:"reader"`
	Author string `json:"author"`
}

// Choice is what the user chose, as it is saved. Without one everybody is told
// everything.
type Choice []byte

// All returns what is hidden.
func (c Choice) All() ([]Hidden, error) {
	var all []Hidden
	if len(c) > 0 && (json.Unmarshal(c, &all) != nil || slices.ContainsFunc(all, func(h Hidden) bool { return h.Author == "" })) {
		return nil, errors.New("the choice of whose work is told cannot be read")
	}
	return all, nil
}

// With returns the choice after one more click. Without a reader it counts for
// all: told then also ends what was hidden from single ones.
func (c Choice) With(h Hidden, told bool) (Choice, error) {
	if h.Author == "" {
		return nil, errors.New("the engine whose work is shared is missing")
	}
	all, err := c.All()
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(o Hidden) bool {
		return o == h || told && h.Reader == "" && o.Author == h.Author
	})
	if !told {
		all = append(all, h)
	}
	return json.Marshal(all)
}

// Told returns whose work a reader is told. When the reader is not known, what is
// hidden from anybody is hidden.
func Told(all []Hidden, reader string) func(author string) bool {
	return func(author string) bool {
		return !slices.ContainsFunc(all, func(h Hidden) bool {
			return h.Author == author && (h.Reader == "" || reader == "" || h.Reader == reader)
		})
	}
}
