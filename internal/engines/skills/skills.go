package skills

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	most    = 500      // skills of one place
	maxHead = 64 << 10 // of a file that is read
)

// Whose skill it is.
const (
	User    = "user"
	Project = "project"
	Plugin  = "plug-in"
)

// Skill is one skill as its file describes it. Its words come from that file and are
// only shown: nothing here follows them, and no engine gets them from here.
type Skill struct {
	Name, About string
	Engine      string // the engine that loads it by itself: "claude" or "codex"
	Whose       string
	Plugin      string // the name of the plug-in, or ""
	Path        string // of its SKILL.md
}

// Find lists the skills that the engines find in their folders for a project. The
// variables of the environment that move those folders count, as they do for the
// engines. A skill that cannot be read is left out.
func Find(env []string, project string) (all []Skill) {
	values := map[string]string{}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	home := values["HOME"]
	at := func(variable, base string, more ...string) string {
		if set := values[variable]; filepath.IsAbs(set) {
			return set
		}
		if base == "" {
			return ""
		}
		return filepath.Join(append([]string{base}, more...)...)
	}
	claude, codex := at("CLAUDE_CONFIG_DIR", home, ".claude"), at("CODEX_HOME", home, ".codex")
	add := func(folder string, like Skill) {
		if folder != "" {
			all = append(all, in(folder, like)...)
		}
	}
	below := func(folder string, more ...string) string {
		if folder == "" {
			return ""
		}
		return filepath.Join(append([]string{folder}, more...)...)
	}
	add(below(project, ".claude", "skills"), Skill{Engine: "claude", Whose: Project})
	add(below(claude, "skills"), Skill{Engine: "claude", Whose: User})
	for _, p := range plugins(at("CLAUDE_CODE_PLUGIN_CACHE_DIR", claude, "plugins"), project) {
		add(filepath.Join(p.folder, "skills"), Skill{Engine: "claude", Whose: Plugin, Plugin: p.name})
	}
	add(below(project, ".agents", "skills"), Skill{Engine: "codex", Whose: Project})
	add(below(home, ".agents", "skills"), Skill{Engine: "codex", Whose: User})
	add(below(codex, "skills"), Skill{Engine: "codex", Whose: User})
	return all
}

// in reads the skills of one folder, each in a folder of its own.
func in(folder string, like Skill) (all []Skill) {
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || len(all) == most {
			continue
		}
		path := filepath.Join(folder, e.Name(), "SKILL.md")
		head, ok := read(path)
		if !ok {
			continue
		}
		one := like
		one.Path, one.Name, one.About = path, line(head["name"], 80), line(head["description"], 300)
		if one.Name == "" {
			one.Name = line(e.Name(), 80)
		}
		all = append(all, one)
	}
	return all
}

// read returns the fields between the two lines of dashes at the beginning of a file.
func read(path string) (map[string]string, bool) {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxHead))
	if err != nil {
		return nil, false
	}
	fields := map[string]string{}
	text, ok := strings.CutPrefix(strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n"), "---\n")
	if !ok {
		return fields, true
	}
	last := ""
	for text != "" {
		var row string
		row, text, _ = strings.Cut(text, "\n")
		if strings.TrimRight(row, " ") == "---" {
			break
		}
		name, value, found := strings.Cut(row, ":")
		switch {
		case row != strings.TrimLeft(row, " \t"): // goes on with the field before it
			if last != "" {
				fields[last] = strings.TrimSpace(fields[last] + " " + strings.TrimSpace(row))
			}
		case found:
			last = strings.TrimSpace(name)
			value = strings.TrimSpace(value)
			if slices.Contains([]string{">", "|", ">-", "|-", ">+", "|+"}, value) {
				value = ""
			}
			if n := len(value); n > 1 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
				value = value[1 : n-1]
			}
			fields[last] = value
		default:
			last = ""
		}
	}
	return fields, true
}

func line(text string, limit int) string {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)), " ")
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

type plugin struct{ name, folder string }

// plugins are those that Claude Code has installed for the user or for this project.
func plugins(folder, project string) (all []plugin) {
	if folder == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(folder, "installed_plugins.json"))
	if err != nil {
		return nil
	}
	var file struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	type install struct {
		Scope   string `json:"scope"`
		Path    string `json:"installPath"`
		Project string `json:"projectPath"`
	}
	for id, raw := range file.Plugins {
		var installs []install
		if json.Unmarshal(raw, &installs) != nil { // the older form has only one
			var one install
			if json.Unmarshal(raw, &one) != nil {
				continue
			}
			installs = []install{one}
		}
		name, _, _ := strings.Cut(id, "@")
		for _, one := range installs {
			if filepath.IsAbs(one.Path) && (one.Project == "" || one.Project == project) {
				all = append(all, plugin{line(name, 80), one.Path})
				break
			}
		}
	}
	slices.SortFunc(all, func(a, b plugin) int { return strings.Compare(a.name+a.folder, b.name+b.folder) })
	return all
}
