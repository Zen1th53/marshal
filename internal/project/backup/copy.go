package backup

import (
	"archive/zip"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Manifest is what a copy says about itself. It lies in the copy.
type Manifest struct {
	Form    int       `json:"form"`
	Project string    `json:"project"`
	Folder  string    `json:"folder"` // the project's folder when the copy was made
	Made    time.Time `json:"made"`
	Safety  bool      `json:"safety,omitempty"` // Marshal made it by itself before another one was brought back
	Places  []string  `json:"places,omitempty"`
	Absent  []string  `json:"absent,omitempty"` // named, but not there when the copy was made
	Files   []file    `json:"files"`
	Taken   []Taken   `json:"taken,omitempty"` // an older Marshal reads past it
}

type file struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Hash string `json:"sha256"`
}

// Copy is a saved copy. ID is its name in the folder of the copies.
type Copy struct {
	ID   string
	Size int64 // of the copy, in bytes
	Manifest
}

const (
	form     = 2 // with single files among the places; without them a copy says 1
	suffix   = ".marshal-copy"
	manifest = "manifest.json"
	journal  = "journal.jsonl"
	records  = "records"
	places   = "places"
	idTime   = "20060102-150405" // begins the ID of a copy
)

var (
	errNewer = errors.New("A newer Marshal made this copy.")
	// ErrDamaged refuses a copy that is not whole any more.
	ErrDamaged = errors.New("This copy is damaged.")
	// ErrGone means that there is no such copy.
	ErrGone = errors.New("This copy is no longer available.")

	copyID     = regexp.MustCompile(`^[0-9a-z-]+$`)
	recordName = regexp.MustCompile(`^records/[0-9a-f]{64}/[0-9a-f]{64}\.record$`)
	placeName  = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*(/[a-z0-9-]+(\.[a-z0-9-]+)+)?$`)
)

// single reports whether a place is one file. The dot says so.
func single(place string) bool { return strings.Contains(place, ".") }

// Shelf is the folder with the copies of all projects of this user.
type Shelf struct {
	Dir string

	naming sync.Mutex // held to remove a copy, or to put a cleaned one in its place

	mu    sync.Mutex
	wakes map[chan struct{}]bool // one for each Changed that runs
}

// Save copies the records, the journal and the named places from home, the
// project's state place. A place is named as "architecture" or, for a folder in
// it, "architecture/map". A last name with a dot is one file:
// "architecture/map.json". Of one that is not there the copy says so.
func (s *Shelf) Save(home string, m Manifest) (Copy, error) {
	c, err := s.save(home, m)
	if err != nil {
		return Copy{}, plain(err, "Marshal could not save the copy.")
	}
	return c, nil
}

func (s *Shelf) save(home string, m Manifest) (Copy, error) {
	m.Form, m.Made, m.Files, m.Absent = 1, time.Now().UTC(), nil, nil
	var there []string
	for _, p := range m.Places {
		p = strings.ToLower(p)
		if !placeName.MatchString(p) || !safeParents(home, places+"/"+p) {
			return Copy{}, errors.New("Marshal could not save the selected place.")
		}
		info, err := os.Lstat(filepath.Join(home, places, filepath.FromSlash(p)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !slices.Contains(m.Absent, p) {
				m.Absent = append(m.Absent, p)
			}
		case err != nil:
			return Copy{}, err
		case slices.Contains(there, p):
		case single(p) && info.Mode().IsRegular(), !single(p) && info.IsDir():
			there = append(there, p)
		default:
			return Copy{}, errors.New("Marshal could not save the selected place.")
		}
	}
	m.Places = slices.DeleteFunc(slices.Clone(there), func(p string) bool { // one that lies in another
		return slices.ContainsFunc(there, func(o string) bool { return strings.HasPrefix(p, o+"/") })
	})
	if slices.ContainsFunc(m.Places, single) {
		m.Form = form
	}
	return s.keep(m.Made, func(f *os.File) error {
		z := zip.NewWriter(f)
		roots := []string{journal, records}
		for _, p := range m.Places {
			roots = append(roots, path.Join(places, p))
		}
		for _, root := range roots {
			err := filepath.WalkDir(filepath.Join(home, filepath.FromSlash(root)), func(at string, e fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) {
					return nil // not there, or gone meanwhile
				}
				if err == nil && !e.IsDir() && !e.Type().IsRegular() {
					return errors.New("Marshal cannot copy a link or special file.")
				}
				if err != nil || !e.Type().IsRegular() || root == records && strings.HasPrefix(e.Name(), unfinished) { // a save that did not end
					return err
				}
				rel, err := filepath.Rel(home, at)
				if err != nil {
					return err
				}
				name := filepath.ToSlash(rel)
				if !m.allows(name) {
					return errors.New("Marshal could not include a saved file.")
				}
				one, err := put(z, name, at)
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				m.Files = append(m.Files, one)
				return err
			})
			if err != nil {
				return err
			}
		}
		return end(z, m)
	})
}

func put(z *zip.Writer, name, from string) (file, error) {
	in, err := os.Open(from)
	if err != nil {
		return file{}, err
	}
	defer in.Close()
	w, err := z.Create(name)
	if err != nil {
		return file{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), in)
	return file{name, n, hex.EncodeToString(sum.Sum(nil))}, err
}

// keep writes a copy beside the others, checks it, and only then names it.
func (s *Shelf) keep(made time.Time, write func(*os.File) error) (c Copy, err error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Copy{}, err
	}
	err = s.beside(write, func(name string, m Manifest) error {
		if made.IsZero() {
			made = m.Made
		}
		random := make([]byte, 4)
		rand.Read(random) // never fails
		id := made.UTC().Format(idTime) + "-" + hex.EncodeToString(random)
		if err := os.Rename(name, s.file(id)); err != nil {
			return err
		}
		s.wake()
		c, err = s.read(id)
		return err
	})
	return c, err
}

// beside writes a file beside the copies and hands it to then when it is a whole copy.
// What then does not rename is removed.
func (s *Shelf) beside(write func(*os.File) error, then func(name string, m Manifest) error) error {
	f, err := os.CreateTemp(s.Dir, unfinished+"*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // finds nothing after the rename
	err = write(f)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	m, err := check(f.Name(), nil)
	if err != nil {
		return err
	}
	return then(f.Name(), m)
}

// Take adds a copy that was carried here from elsewhere, when it is whole.
func (s *Shelf) Take(from io.Reader) (Copy, error) {
	c, err := s.keep(time.Time{}, func(f *os.File) error {
		_, err := io.Copy(f, from)
		return err
	})
	if err != nil {
		return Copy{}, plain(err, "Marshal could not import the copy.")
	}
	return c, nil
}

// List returns the copies, the newest first. Those that cannot be read are left
// out, and counted.
func (s *Shelf) List() (all []Copy, unreadable int, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, plain(err, "Marshal could not list the copies.")
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok {
			continue
		}
		c, err := s.read(id)
		if errors.Is(err, ErrGone) {
			continue
		}
		if err != nil {
			unreadable++
			continue
		}
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b Copy) int { return cmp.Or(b.Made.Compare(a.Made), cmp.Compare(a.ID, b.ID)) })
	return all, unreadable, nil
}

// read reads what a copy says about itself, without checking its files.
func (s *Shelf) read(id string) (Copy, error) {
	file, err := s.find(id)
	if err != nil {
		return Copy{}, err
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return Copy{}, ErrDamaged
	}
	defer z.Close()
	m, err := says(&z.Reader)
	if err != nil {
		return Copy{}, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return Copy{}, err
	}
	return Copy{ID: id, Size: info.Size(), Manifest: m}, nil
}

// Check reads a copy through and refuses one that is not whole.
func (s *Shelf) Check(id string) error {
	file, err := s.find(id)
	if err == nil {
		_, err = check(file, nil)
	}
	if err != nil {
		return plain(err, "Marshal could not check the copy.")
	}
	return nil
}

// Open gives a copy as one file, to be carried elsewhere.
func (s *Shelf) Open(id string) (io.ReadCloser, error) {
	file, err := s.find(id)
	if err != nil {
		return nil, err
	}
	return os.Open(file)
}

// Remove removes a copy. Removing one that is not there is no error.
func (s *Shelf) Remove(id string) error {
	file, err := s.find(id)
	if errors.Is(err, ErrGone) {
		return nil
	}
	if err == nil {
		s.naming.Lock()
		err = os.Remove(file)
		s.naming.Unlock()
		s.wake()
	}
	return err
}

func (s *Shelf) file(id string) string { return filepath.Join(s.Dir, id+suffix) }

func (s *Shelf) find(id string) (string, error) {
	if !copyID.MatchString(id) {
		return "", ErrGone
	}
	if _, err := os.Stat(s.file(id)); errors.Is(err, fs.ErrNotExist) {
		return "", ErrGone
	} else if err != nil {
		return "", err
	}
	return s.file(id), nil
}

const longestManifest = 256 << 20

func says(z *zip.Reader) (m Manifest, err error) {
	for _, f := range z.File {
		if f.Name != manifest {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return m, ErrDamaged
		}
		data, err := io.ReadAll(io.LimitReader(in, longestManifest+1)) // fails when its checksum does not fit
		in.Close()
		if err != nil || len(data) > longestManifest || json.Unmarshal(data, &m) != nil {
			return m, ErrDamaged
		}
		if m.Form < 1 || m.Project == "" || m.Folder == "" || m.Made.IsZero() {
			return m, ErrDamaged
		}
		if m.Form > form {
			return m, errNewer
		}
		for _, p := range m.Places {
			if slices.Contains(m.Absent, p) {
				return m, ErrDamaged
			}
			if single(p) && !slices.ContainsFunc(m.Files, func(f file) bool { return f.Name == places+"/"+p }) {
				return m, ErrDamaged
			}
		}
		for _, p := range slices.Concat(m.Places, m.Absent) {
			if !placeName.MatchString(p) {
				return m, ErrDamaged
			}
		}
		return m, nil
	}
	return m, ErrDamaged
}

// allows reports whether a file of this name belongs into a copy.
func (m Manifest) allows(name string) bool {
	if name == journal || recordName.MatchString(name) {
		return true
	}
	return fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name)) && !strings.Contains(name, `\`) &&
		slices.ContainsFunc(m.Places, func(p string) bool {
			if p = places + "/" + p; single(p) {
				return name == p
			}
			return strings.HasPrefix(name, p+"/")
		})
}

// check reads the whole copy, and hands each file to use when that is given.
// Nothing may be missing, changed or there without being named.
func check(file string, use func(name string, in io.Reader) error) (Manifest, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return Manifest{}, ErrDamaged
	}
	defer z.Close()
	m, err := says(&z.Reader)
	if err != nil {
		return m, err
	}
	there := map[string]*zip.File{}
	for _, f := range z.File {
		if there[f.Name] != nil {
			return m, ErrDamaged
		}
		there[f.Name] = f
	}
	if len(there) != len(m.Files)+1 {
		return m, ErrDamaged
	}
	for _, f := range m.Files {
		packed := there[f.Name]
		delete(there, f.Name)
		if packed == nil || f.Size < 0 || uint64(f.Size) != packed.UncompressedSize64 || !m.allows(f.Name) {
			return m, ErrDamaged
		}
		in, err := packed.Open()
		if err != nil {
			return m, ErrDamaged
		}
		sum := sha256.New()
		counted := &counter{}
		// One byte more than it says is enough to see that it says too little.
		read := io.TeeReader(io.LimitReader(in, f.Size+1), io.MultiWriter(sum, counted))
		if use != nil {
			if err := use(f.Name, read); err != nil {
				in.Close()
				return m, err
			}
		} else if _, err := io.Copy(io.Discard, read); err != nil {
			in.Close()
			return m, ErrDamaged
		}
		in.Close()
		if counted.n != f.Size || hex.EncodeToString(sum.Sum(nil)) != f.Hash {
			return m, ErrDamaged
		}
	}
	return m, nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// Do not follow a link in a nested place during either save or replacement.
func safeParents(home, name string) bool {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		info, err := os.Lstat(filepath.Join(home, dir))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func plain(err error, message string) error {
	for _, known := range []error{ErrDamaged, ErrGone, errNewer} {
		if errors.Is(err, known) {
			return known
		}
	}
	if err == nil {
		return nil
	}
	return errors.New(message)
}
