package played

import (
	"embed"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/engines/played/script"
)

//go:embed walk.play quiet.play
var scripts embed.FS

// Process is a running program that speaks over its input and output.
type Process interface {
	Input() io.WriteCloser
	Output() io.ReadCloser
	Stop() error
}

// Play is a script that was read.
type Play struct{ script *script.Script }

// Stage is what the played agents of one Marshal have in common.
type Stage struct {
	// Start starts a tool server for an agent.
	Start func(program string, args []string, folder string, env []string) (Process, error)
	// Faster divides every pause. 0 leaves them as the script has them.
	Faster int

	mu   sync.Mutex
	back map[int]time.Time // when a limit is free again, by the line of its step
	full time.Time         // the same for the last one of the whole account
}

// passes is how long after its time a limit lets the refused message through.
const passes = time.Minute

// limited says until when a limit refuses a message, and false when its time has just
// come, so that the message goes through this once.
func (s *Stage) limited(step script.Step) (until time.Time, refused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, was := time.Now(), s.back[step.Line]
	if !was.IsZero() && !now.Before(was) {
		delete(s.back, step.Line)
		if now.Sub(was) < passes {
			return time.Time{}, false
		}
		was = time.Time{}
	}
	if was.IsZero() {
		// Whole seconds, as the protocol tells it.
		was = now.Add(step.For).Truncate(time.Second).Add(time.Second)
		if s.back == nil {
			s.back = map[int]time.Time{}
		}
		s.back[step.Line] = was
		if step.Text == "" {
			s.full = was
		}
	}
	return was, true
}

// fullUntil is when the last limit of the whole account is free again.
func (s *Stage) fullUntil() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.full
}

// Read reads the script at a place. A script of this node that is named there and is not
// there yet is written there first. An error is a sentence for whoever runs the trial.
func (s *Stage) Read(path string) (*Play, error) {
	name := filepath.Base(path)
	bad := func(why string) error {
		return errors.New("The script of the played engine cannot be used: " + name + ": " + why + ".")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if data, err = scripts.ReadFile(name); err != nil {
			return nil, bad("the file is not there")
		}
		if err = writeNew(path, data); errors.Is(err, fs.ErrExist) {
			data, err = os.ReadFile(path)
		} else if err != nil {
			return nil, bad("it could not be written there")
		}
	}
	if err != nil {
		return nil, bad("the file cannot be read")
	}
	if !utf8.Valid(data) {
		return nil, bad("the text is damaged")
	}
	read, err := script.Parse(string(data))
	if err != nil {
		return nil, bad(err.Error())
	}
	return &Play{read}, nil
}

// Free reports whether a mode of the script at a place changes files without asking.
func Free(path, mode string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	read, err := script.Parse(string(data))
	return err == nil && slices.ContainsFunc(read.Modes, func(m script.Mode) bool { return m.ID == mode && !m.Rest })
}

// writeNew writes a file at once, so that another Marshal never reads half of it.
func writeNew(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".played-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Never replace a script created since the first read.
	return os.Link(f.Name(), path)
}
