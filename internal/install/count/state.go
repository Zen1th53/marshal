package count

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Counter struct {
	Folder, Address, Version string
	Now                      func() time.Time
	Enabled                  func() bool
}

type state struct {
	Answer, ID, PublicKey, Origin string
	Registered                    bool
	Last                          time.Time
}

var unavailable = errors.New("Marshal could not save the usage count choice.")

// Lock the directory so that replacing the file never releases the lock
// between two simultaneous starts.
func (c Counter) locked(use func(*state, func() error) error) error {
	if !filepath.IsAbs(c.Folder) {
		return unavailable
	}
	dir := filepath.Join(c.Folder, "count")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return unavailable
	}
	f, err := os.Open(dir)
	if err != nil {
		return unavailable
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		return unavailable
	}
	path := filepath.Join(dir, "choice.json")
	var s state
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &s) != nil {
			return unavailable
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return unavailable
	}
	return use(&s, func() error {
		tmp, err := os.CreateTemp(dir, "choice-")
		if err != nil {
			return unavailable
		}
		defer os.Remove(tmp.Name())
		err = json.NewEncoder(tmp).Encode(s)
		if tmp.Close() != nil || err != nil || os.Rename(tmp.Name(), path) != nil {
			return unavailable
		}
		return nil
	})
}

func (c Counter) Choice() (ask, yes bool) {
	if !c.available() || c.Enabled == nil {
		return false, false
	}
	c.locked(func(s *state, _ func() error) error {
		ask, yes = s.Answer == "", s.Answer == "yes"
		return nil
	})
	return
}

func (c Counter) Set(ctx context.Context, yes bool) error {
	return c.locked(func(s *state, save func() error) error {
		if yes {
			s.Answer = "yes"
			return save()
		}
		var withdrawal string
		if s.Answer == "yes" && s.Registered {
			_, withdrawal = c.bodies(s, save, "telemetry_opt_out")
		}
		// The server preserves the opt-out flag on re-registration.
		*s = state{Answer: "no", Last: s.Last}
		if err := save(); err != nil {
			return err
		}
		if withdrawal != "" {
			c.post(ctx, "/v1/telemetry/events", withdrawal, &struct{}{})
		}
		return nil
	})
}
