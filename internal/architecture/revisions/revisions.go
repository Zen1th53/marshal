package revisions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Map is the whole map: parts, lines between them, and areas.
type Map struct {
	Limit   string            `json:"limit,omitempty"`
	Imports map[string]string `json:"imports,omitempty"` // code evidence for lines labeled by the engine
	Exact   bool              `json:"exact,omitempty"`   // code lines join the actual file owners
	Split   bool              `json:"split,omitempty"`   // a Go package has files in several parts, and their uses are drawn
	Title   string            `json:"title"`
	Parts   []Part            `json:"parts"`
	Lines   []Line            `json:"lines"`
	Areas   []Area            `json:"areas,omitempty"`
}

// Part is a piece of the project. Its files are named one by one.
type Part struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Does   string   `json:"does"`
	Parent string   `json:"parent,omitempty"`
	Files  []string `json:"files,omitempty"` // its own, without those of the parts in it
}

// Line says that one part uses another.
type Line struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Label  string `json:"label,omitempty"`
	Stated bool   `json:"stated,omitempty"` // somebody said so; the code read does not show it

	Package bool `json:"package,omitempty"` // both parts are in one Go package, so it is no import
}

// Area is a named group of parts.
type Area struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Parts []string `json:"parts"`
}

// By is the engine and the model that drew a map, for the screen. It is empty when
// no engine did, or when that is not known.
type By struct {
	Engine string `json:"engine,omitempty"`
	Model  string `json:"model,omitempty"`
}

// Revision is one kept map.
type Revision struct {
	Number int       `json:"number"`
	Digest string    `json:"digest"` // of the map only
	Made   time.Time `json:"made"`
	Why    string    `json:"why"`
	By     By        `json:"by,omitzero"`
	Map    Map       `json:"map"`

	Accepted bool `json:"-"`
}

var (
	// ErrNone says that there is no map.
	ErrNone = errors.New("there is no map yet")
	// ErrChanged says that somebody saved a newer map meanwhile.
	ErrChanged = errors.New("the map changed; choose again")
)

var idShape = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Check says everything that is wrong with a map, one plain sentence each.
// source tells for every file of the project whether it is code.
func Check(m Map, source map[string]bool) []string {
	var wrong []string
	say := func(format string, args ...any) { wrong = append(wrong, fmt.Sprintf(format, args...)) }
	if strings.TrimSpace(m.Title) == "" {
		say("the map has no title")
	}
	if len(m.Parts) == 0 {
		say("the map has no parts")
	}
	parent, owner, full := map[string]string{}, map[string]string{}, map[string]bool{}
	for _, p := range m.Parts {
		if !idShape.MatchString(p.ID) {
			say("the part id %q may have only small letters, digits and hyphens", p.ID)
		}
		if _, twice := parent[p.ID]; twice {
			say("two parts have the id %q", p.ID)
		}
		parent[p.ID] = p.Parent
		if strings.TrimSpace(p.Name) == "" {
			say("the part %q has no name", p.ID)
		}
	}
	for _, p := range m.Parts {
		if _, ok := parent[p.Parent]; p.Parent != "" && !ok {
			say("the part %q lies in %q, which does not exist", p.ID, p.Parent)
		}
		seen := map[string]bool{}
		for id := p.ID; id != ""; id = parent[id] {
			if seen[id] {
				say("the part %q lies inside itself", p.ID)
				break
			}
			seen[id] = true
			full[id] = full[id] || len(p.Files) > 0
		}
		for _, f := range p.Files {
			if _, ok := source[f]; !ok {
				say("the file %s of the part %q does not exist", f, p.ID)
			}
			if other, ok := owner[f]; ok {
				say("the file %s is in two parts, %q and %q", f, other, p.ID)
			}
			owner[f] = p.ID
		}
	}
	for _, p := range m.Parts {
		if !full[p.ID] {
			say("the part %q has no files", p.ID)
		}
	}
	var free []string
	for f, code := range source {
		if code && owner[f] == "" {
			free = append(free, f)
		}
	}
	sort.Strings(free)
	for _, f := range free {
		say("the file %s is in no part", f)
	}
	ids := map[string]bool{}
	for _, l := range m.Lines {
		_, from := parent[l.From]
		_, to := parent[l.To]
		if l.ID == "" || ids[l.ID] {
			say("the line id %q is empty or used twice", l.ID)
		}
		ids[l.ID] = true
		if !from || !to || l.From == l.To {
			say("the line %q does not join two parts", l.ID)
		}
	}
	ids = map[string]bool{}
	for _, a := range m.Areas {
		if a.ID == "" || ids[a.ID] || strings.TrimSpace(a.Name) == "" || len(a.Parts) == 0 {
			say("the area %q needs its own id, a name and parts", a.ID)
		}
		ids[a.ID] = true
		for _, p := range a.Parts {
			if _, ok := parent[p]; !ok {
				say("the area %q names the part %q, which does not exist", a.ID, p)
			}
		}
	}
	return wrong
}

// Digest is the same for the same map, in whatever order its pieces are given.
func Digest(m Map) string {
	data, _ := json.Marshal(sorted(m)) // plain values only
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sorted(m Map) Map {
	m.Parts, m.Lines, m.Areas = slices.Clone(m.Parts), slices.Clone(m.Lines), slices.Clone(m.Areas)
	if m.Parts == nil {
		m.Parts = []Part{}
	}
	if m.Lines == nil {
		m.Lines = []Line{}
	}
	for i := range m.Parts {
		m.Parts[i].Files = slices.Sorted(slices.Values(m.Parts[i].Files))
	}
	for i := range m.Areas {
		m.Areas[i].Parts = slices.Sorted(slices.Values(m.Areas[i].Parts))
	}
	sort.Slice(m.Parts, func(i, j int) bool { return m.Parts[i].ID < m.Parts[j].ID })
	sort.Slice(m.Lines, func(i, j int) bool { return m.Lines[i].ID < m.Lines[j].ID })
	sort.Slice(m.Areas, func(i, j int) bool { return m.Areas[i].ID < m.Areas[j].ID })
	return m
}

// Book keeps the revisions of one project's map in a folder, a file for each. A
// written revision never changes.
type Book struct{ folder string }

// In returns the book in a folder. It does not touch the disk.
func In(folder string) *Book { return &Book{folder: folder} }

// All returns every revision, the newest first.
func (b *Book) All() ([]Revision, error) {
	numbers, err := b.numbers(".json")
	if err != nil {
		return nil, err
	}
	var out []Revision
	for _, n := range numbers {
		r, err := b.read(n)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Newest returns the newest revision, or the newest accepted one.
func (b *Book) Newest(accepted bool) (Revision, error) {
	ending := ".json"
	if accepted {
		ending = ".accepted"
	}
	numbers, err := b.numbers(ending)
	if err != nil {
		return Revision{}, err
	}
	if len(numbers) == 0 {
		return Revision{}, ErrNone
	}
	return b.read(numbers[0])
}

// At returns one revision.
func (b *Book) At(number int) (Revision, error) {
	r, err := b.read(number)
	if errors.Is(err, fs.ErrNotExist) {
		return Revision{}, fmt.Errorf("there is no revision %d of the map", number)
	}
	return r, err
}

// Return makes an earlier revision the newest one again, as a new revision that
// waits to be accepted. Its files are not held against the project of today.
func (b *Book) Return(number int) (Revision, error) {
	r, err := b.At(number)
	if err != nil {
		return Revision{}, err
	}
	newest, err := b.Newest(false)
	if err != nil {
		return Revision{}, err
	}
	return b.Save(r.Map, newest.Number, fmt.Sprintf("Returned to revision %d", number), r.By)
}

// Save keeps a map after revision base, which is 0 for the first map. It is
// refused when base is no longer the newest. A map equal to the newest one makes
// no new revision.
func (b *Book) Save(m Map, base int, why string, by By) (Revision, error) {
	newest, err := b.Newest(false)
	if err != nil && !errors.Is(err, ErrNone) {
		return Revision{}, err
	}
	if newest.Number != base {
		return Revision{}, ErrChanged
	}
	m = sorted(m)
	digest := Digest(m)
	if newest.Digest == digest {
		return newest, nil
	}
	r := Revision{Number: base + 1, Digest: digest, Made: time.Now().UTC(), Why: why, By: by, Map: m}
	return r, b.write(b.file(r.Number, ".json"), func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", " ")
		return enc.Encode(r)
	})
}

// Accept marks a revision as the one the user agreed to.
func (b *Book) Accept(number int, digest string) error {
	r, err := b.Newest(false)
	if err != nil {
		return err
	}
	if r.Number != number || r.Digest != digest {
		return ErrChanged
	}
	if r.Accepted {
		return nil
	}
	return b.write(b.file(number, ".accepted"), func(w io.Writer) error { _, err := io.WriteString(w, digest); return err })
}

func (b *Book) file(number int, ending string) string {
	return filepath.Join(b.folder, fmt.Sprintf("%06d%s", number, ending))
}

// write makes a new file, whole or not at all. A file that exists already means
// that another program was faster.
func (b *Book) write(name string, encode func(io.Writer) error) error {
	if err := os.MkdirAll(b.folder, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(b.folder, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = encode(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Link(f.Name(), name); errors.Is(err, fs.ErrExist) {
		return ErrChanged
	} else if err != nil {
		return err
	}
	return nil
}

func (b *Book) read(number int) (Revision, error) {
	data, err := os.ReadFile(b.file(number, ".json"))
	if err != nil {
		return Revision{}, err
	}
	var r Revision
	if err := json.Unmarshal(data, &r); err != nil || r.Number != number || Digest(r.Map) != r.Digest {
		return Revision{}, fmt.Errorf("revision %d of the map is damaged", number)
	}
	mark, err := os.ReadFile(b.file(number, ".accepted"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Revision{}, err
	}
	if err == nil && string(mark) != r.Digest {
		return Revision{}, fmt.Errorf("the acceptance of map revision %d is damaged", number)
	}
	r.Accepted = err == nil
	return r, nil
}

func (b *Book) numbers(ending string) ([]int, error) {
	list, err := os.ReadDir(b.folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []int
	for _, d := range list {
		if name, ok := strings.CutSuffix(d.Name(), ending); ok {
			if n, err := strconv.Atoi(name); err == nil {
				out = append(out, n)
			}
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out, nil
}
