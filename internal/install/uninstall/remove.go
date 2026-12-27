package uninstall

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var (
	backup   = regexp.MustCompile(`^marshal\.[0-9]{8}-[0-9]{6}(\.[0-9]{9})?$`)
	staging  = regexp.MustCompile(`^\.marshal-(update-[0-9]+|install\.[A-Za-z0-9]{6})$`)
	report   = regexp.MustCompile(`^(reports-sent\.jsonl|reports-sent-[0-9]+\.new|report-[0-9]{8}-[0-9]{6}-[0-9]+\.(json|new)|crash-[0-9]+\.(trace|new))$`)
	changed  = errors.New("Marshal could not verify the installed program. Restart Marshal before removing it.")
	launched = capture(os.Executable())
)

type installation struct {
	path string
	info os.FileInfo
}

func capture(path string, err error) installation {
	if err != nil {
		return installation{}
	}
	info, _ := os.Lstat(path)
	return installation{path, info}
}

func isMarshal(path string) bool {
	info, err := buildinfo.ReadFile(path)
	return err == nil && info.Path == "github.com/Zen1th53/marshal/cmd/marshal"
}

// Remove leaves the running program in place until cleanup has succeeded.
func Remove(folder string) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || !filepath.IsAbs(folder) {
		return errors.New("Marshal could not locate its folders for removal.")
	}
	shell := os.Getenv("ZDOTDIR")
	if !filepath.IsAbs(shell) {
		shell = home
	}
	return launched.remove(home, shell, folder, isMarshal)
}

func same(path string, info os.FileInfo) bool {
	now, err := os.Lstat(path)
	return err == nil && info != nil && info.Mode().IsRegular() && os.SameFile(now, info) && info.Size() == now.Size() && info.ModTime().Equal(now.ModTime())
}

func (in installation) remove(home, shell, folder string, program func(string) bool) error {
	if in.path == "" {
		return changed
	}
	if filepath.Base(in.path) != "marshal" {
		return errors.New("Marshal did not install this program file. Delete it by hand.")
	}
	if _, err := os.Lstat(in.path); errors.Is(err, os.ErrNotExist) && in.info != nil {
		return nil
	}
	if !same(in.path, in.info) {
		return changed
	}
	f, err := os.Open(in.path)
	if err != nil {
		return changed
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || !same(in.path, in.info) || !program(in.path) {
		return changed
	}
	bin := filepath.Dir(in.path)
	// First only look, so that a refusal leaves everything as it was.
	probe, err := os.CreateTemp(bin, ".marshal-update-*")
	if err != nil {
		return errors.New("Marshal may not change the folder of its program. The program is still installed.")
	}
	probe.Close()
	os.Remove(probe.Name())
	for _, dry := range []bool{true, false} {
		if err := clean(folder, report.MatchString, nil, dry); err != nil {
			return errors.New("Marshal could not remove all local reports. Close other sessions and try again.")
		}
		if err := clean(bin, func(name string) bool {
			return staging.MatchString(name) || backup.MatchString(name) && program(filepath.Join(bin, name))
		}, in.info, dry); err != nil {
			return errors.New("Marshal could not remove its update files. The program is still installed.")
		}
		for _, name := range []string{".profile", ".bashrc", ".bash_login", ".bash_profile", ".config/fish/conf.d/marshal.fish", ".zshrc"} {
			base := home
			if name == ".zshrc" {
				base = shell
			}
			if err := restore(filepath.Join(base, name), bin, dry); err != nil {
				return errors.New("Marshal could not safely restore a shell start file. The program is still installed.")
			}
		}
	}
	if !same(in.path, in.info) {
		return changed
	}
	if os.Remove(in.path) != nil {
		return errors.New("Marshal could not remove the installed program.")
	}
	return nil
}

// clean removes the owned files of a folder that nobody holds. A dry run
// removes nothing and gives the same refusals.
func clean(folder string, owned func(string) bool, locked os.FileInfo, dry bool) error {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !owned(entry.Name()) {
			continue
		}
		path := filepath.Join(folder, entry.Name())
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err == nil && (locked == nil || !os.SameFile(locked, info)) {
			err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		}
		if err == nil && !same(path, info) {
			err = os.ErrInvalid
		}
		if err == nil && !dry {
			err = os.Remove(path)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Remove only the exact block written by install.sh for this directory. A dry
// run writes the shorter file beside the old one but does not put it in place.
func restore(path, bin string, dry bool) error {
	prefix := regexp.QuoteMeta(filepath.Base(path))
	stage := regexp.MustCompile("^" + prefix + `\.marshal-path-new\.([A-Za-z0-9]{6}|[0-9]{1,10})$`)
	if err := clean(filepath.Dir(path), stage.MatchString, nil, dry); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return os.ErrInvalid
	}
	line := `export PATH="` + bin + `:$PATH"`
	if filepath.Base(path) == "marshal.fish" {
		line = `fish_add_path "` + bin + `"`
	}
	block := []byte("\n# Added by the Marshal installer\n" + line + "\n")
	if !bytes.Contains(data, block) {
		return nil
	}
	rest := bytes.ReplaceAll(data, block, nil)
	if !same(path, info) {
		return os.ErrInvalid
	}
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".marshal-path-new.*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(rest)
	if err == nil {
		err = temp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = temp.Sync()
	}
	if closing := temp.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	if !same(path, info) {
		return os.ErrInvalid
	}
	if dry {
		return nil
	}
	if len(rest) == 0 {
		return os.Remove(path)
	}
	return os.Rename(temp.Name(), path)
}
