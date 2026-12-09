package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// The built-in corpus: small synthetic projects, each with a hand-written
// truth. Every file of a fixture and its expected result live in one text
// file: "-- path --" starts a file, "-- EXPECT.json --" the truth, and a
// line "-- link path -> target --" makes a symbolic link.
//
//go:embed corpus/*.txt
var corpus embed.FS

// Fixture is one project of the built-in corpus.
type Fixture struct {
	Name  string
	Files map[string]string
	Links map[string]string
	// Expect is the hand-written truth.
	Expect Expectation
}

// Expectation is what an exact engine must report for a fixture.
type Expectation struct {
	// Sources are the in-scope source files.
	Sources []string `json:"sources"`
	// Uses are [file, target] for every import of the project's own source:
	// the target is a file, or the directory of a package.
	Uses [][2]string `json:"uses"`
	// Assets are [file, target] for imports of files that are not source.
	Assets [][2]string `json:"assets"`
	// Unknown are [file, specifier, reason] for every undecided import site.
	Unknown [][3]string `json:"unknown"`
	// Constraints are [file, specifier, constraint] for every import site
	// of a file built only in some builds.
	Constraints [][3]string `json:"constraints"`
	// Notes are files listed with a remark that holds nothing.
	Notes []string `json:"notes"`
	// PartEdges are [file, part] under one part per directory.
	PartEdges [][2]string `json:"part_edges"`
	// Unparsed and Unread are files with that problem.
	Unparsed []string `json:"unparsed"`
	Unread   []string `json:"unread"`
	// Status is the verdict of the one-part-per-directory contract.
	Status string `json:"status"`
}

func fixtureNames() []string {
	entries, _ := corpus.ReadDir("corpus")
	var names []string
	for _, e := range entries {
		if e.Name() == "real.txt" {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".txt"))
	}
	sort.Strings(names)
	return names
}

func loadFixture(name string) (Fixture, error) {
	if name == "real" {
		return Fixture{}, fmt.Errorf("no fixture %q in the built-in corpus", name)
	}
	raw, err := corpus.ReadFile("corpus/" + name + ".txt")
	if err != nil {
		return Fixture{}, fmt.Errorf("no fixture %q in the built-in corpus", name)
	}
	f := Fixture{Name: name, Files: map[string]string{}, Links: map[string]string{}}
	current := ""
	var body strings.Builder
	flush := func() error {
		if current == "" {
			return nil
		}
		text := body.String()
		body.Reset()
		if current == "EXPECT.json" {
			return json.Unmarshal([]byte(text), &f.Expect)
		}
		f.Files[current] = text
		return nil
	}
	for _, line := range strings.SplitAfter(string(raw), "\n") {
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, "-- ") && strings.HasSuffix(trimmed, " --") {
			if err := flush(); err != nil {
				return f, fmt.Errorf("fixture %s: %w", name, err)
			}
			header := strings.TrimSuffix(strings.TrimPrefix(trimmed, "-- "), " --")
			if link, ok := strings.CutPrefix(header, "link "); ok {
				from, to, found := strings.Cut(link, " -> ")
				if !found {
					return f, fmt.Errorf("fixture %s: bad link line %q", name, trimmed)
				}
				f.Links[strings.TrimSpace(from)] = strings.TrimSpace(to)
				current = ""
				continue
			}
			current = header
			continue
		}
		if current != "" {
			body.WriteString(line)
		}
	}
	if err := flush(); err != nil {
		return f, fmt.Errorf("fixture %s: %w", name, err)
	}
	return f, nil
}

// materialize writes a fixture into dir and commits it as one Git commit.
func materialize(f Fixture, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, text := range f.Files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			return err
		}
	}
	for name, target := range f.Links {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(target, full); err != nil {
			return err
		}
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A", "-f"},
		{"-c", "user.name=archbench", "-c", "user.email=archbench@example.invalid", "-c", "commit.gpgSign=false", "commit", "-q", "--no-verify", "-m", "fixture " + f.Name},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	return nil
}

func writeFixture(name, dir string) error {
	f, err := loadFixture(name)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	return materialize(f, dir)
}
