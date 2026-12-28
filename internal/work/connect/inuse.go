package connect

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

// A branch is in use when code of its parent uses it, and an old folder also when code anywhere
// else in the project does. It needs no call then, only its card.

var moduleLine = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)

func moduleOf(gomod string) string {
	if found := moduleLine.FindStringSubmatch(gomod); found != nil {
		return found[1]
	}
	return ""
}

// foreign are folders with code that is not the project's own.
func foreign(name string) bool {
	return strings.HasPrefix(name, ".") && name != "." || slices.Contains([]string{"node_modules", "vendor", "venv", "__pycache__"}, name)
}

// useOf reports whether a file outside the branch uses it.
func useOf(file, text, folder, module string) bool {
	leads := fromAnywhere(file, folder, module)
	if path.Dir(file) == path.Dir(folder) {
		leads = fromParent(file, folder)
	}
	return strings.Contains(text, path.Base(folder)) && len(usesOf(file, text, leads)) > 0
}

// InUse reports whether the project uses the branch already.
func InUse(project, folder string) bool {
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer root.Close()
	gomod, _ := root.ReadFile("go.mod") // without one, no import of Go can be told from outside
	found := errors.New("found")
	return fs.WalkDir(root.FS(), ".", func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil && d != nil && d.IsDir():
			return fs.SkipDir // a folder that cannot be read is no reason to look no further
		case err != nil:
			return nil
		case d.IsDir() && (file == folder || foreign(d.Name())):
			return fs.SkipDir
		case !d.Type().IsRegular() || !source(file):
			return nil
		}
		if text, err := root.ReadFile(file); err == nil && useOf(file, string(text), folder, moduleOf(string(gomod))) {
			return found
		}
		return nil
	}) == found
}

// inUseAt is InUse for a commit.
func inUseAt(ctx context.Context, git Git, top, sub, folder, commit string) bool {
	names, _, code := git(ctx, top, "grep", "-l", "-z", "-I", "-F", "-e", path.Base(folder), commit, "--", ":(literal)"+cmp.Or(sub, "."))
	if code != 0 {
		return false
	}
	gomod, _, _ := git(ctx, top, "show", commit+":"+sub+"go.mod")
	for _, name := range strings.Split(names, "\x00") {
		file := strings.TrimPrefix(strings.TrimPrefix(name, commit+":"), sub)
		if !source(file) || strings.HasPrefix(file, folder+"/") || slices.ContainsFunc(strings.Split(path.Dir(file), "/"), foreign) {
			continue
		}
		if text, _, code := git(ctx, top, "show", commit+":"+sub+file); code == 0 && useOf(file, text, folder, moduleOf(gomod)) {
			return true
		}
	}
	return false
}
