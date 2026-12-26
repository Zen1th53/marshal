package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Program is a program that the user installed.
type Program struct {
	Path    string   // where it was found; it can be a link
	Package string   // its name at npm, or ""
	Folders []string // the names of the folders that hold its versions
}

const mostLinks = 16

var (
	ofPackage = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)
	// What follows the version is the installer's own, such as a second number or the system.
	ofFolder = regexp.MustCompile(`^v?([0-9]+(?:\.[0-9]+)+(?:-(?:alpha|beta|rc|preview)[0-9.]*)?)(?:[,@_+-].*)?$`)
)

// Installed is the version of a program, or "" when the disk does not tell it. It starts
// nothing: the version stands in the package at npm, or in the name of a folder such as
// claude/versions/2.1.0 or Cellar/codex/0.9.0. A link is followed step by step, because
// the version can stand on the way as well as at the end.
func Installed(p Program) string {
	path := p.Path
	for range mostLinks {
		if found := p.at(path); found != "" {
			return found
		}
		next, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(path), next)
		}
		path = next
	}
	if real, err := filepath.EvalSymlinks(p.Path); err == nil { // also through folders that are links
		return p.at(real)
	}
	return ""
}

func (p Program) at(path string) string {
	folder := path
	for range 4 {
		folder = filepath.Dir(folder)
		data, err := os.ReadFile(filepath.Join(folder, "package.json"))
		if err != nil {
			continue
		}
		var pack struct{ Name, Version string }
		if json.Unmarshal(data, &pack) == nil && pack.Name != "" && pack.Name == p.Package && ofPackage.MatchString(pack.Version) {
			return pack.Version
		}
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i := len(parts) - 1; i > 0; i-- {
		found := ofFolder.FindStringSubmatch(parts[i])
		if found == nil {
			continue
		}
		of := i - 1
		for of > 0 && slices.Contains([]string{"versions", "bundles", "releases"}, parts[of]) {
			of--
		}
		name, _, _ := strings.Cut(parts[of], "@") // such as claude-code@latest
		if slices.Contains(p.Folders, name) {
			return found[1]
		}
	}
	return ""
}
