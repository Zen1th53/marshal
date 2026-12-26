package replace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Place is a program file that is about to be replaced.
type Place struct {
	program string
	mode    os.FileMode
	new     *os.File // the new file, beside the program
}

// Prepare makes an empty new file beside the program, so that a folder in which
// nothing can be written is known before anything is downloaded. Call Discard at
// the end in any case. An error is one plain sentence.
func Prepare(program string) (*Place, error) {
	if real, err := filepath.EvalSymlinks(program); err == nil {
		program = real
	}
	info, err := os.Stat(program)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Marshal could not find its own program file, so nothing was changed.")
	}
	folder := filepath.Dir(program)
	file, err := os.CreateTemp(folder, ".marshal-update-*")
	if err != nil {
		return nil, fmt.Errorf("Marshal cannot be updated here, because you may not write in the folder %s.", folder)
	}
	return &Place{program: program, mode: info.Mode().Perm() | 0o100, new: file}, nil
}

// Discard removes what is left of the new file. After Put it does nothing.
func (p *Place) Discard() {
	p.new.Close()
	os.Remove(p.new.Name())
}

// Put writes the new program and gives it the old one's name in one step, so
// that there is a whole program under this name at every moment. The old one
// stays beside it; its path is returned.
func (p *Place) Put(content []byte, now time.Time) (kept string, err error) {
	_, err = p.new.Write(content)
	if err == nil {
		err = p.new.Chmod(p.mode)
	}
	if err == nil {
		err = p.new.Sync()
	}
	if closing := p.new.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return "", errors.New("The new program could not be written, so nothing was changed.")
	}
	kept = p.program + "." + now.Format("20060102-150405")
	if err := keep(p.program, kept); err != nil {
		return "", errors.New("The old program could not be kept, so nothing was changed.")
	}
	if err := os.Rename(p.new.Name(), p.program); err != nil {
		os.Remove(kept)
		return "", errors.New("The old program could not be replaced, so nothing was changed.")
	}
	return kept, nil
}

// keep gives a file a second name, or copies it where that is not possible. It
// never overwrites.
func keep(from, to string) error {
	err := os.Link(from, to)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closing := out.Close(); err == nil {
		err = closing
	}
	if err != nil {
		os.Remove(to)
	}
	return err
}
