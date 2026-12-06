package archconform

import (
	"io"
	"maps"
	"path"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type jsWorkspaceLink uint8

const (
	jsLinkUnrelated jsWorkspaceLink = iota
	jsLinkUnverified
	jsLinkKnown
)

type pnpmImporter struct {
	Dependencies         map[string]pnpmDependency `yaml:"dependencies"`
	DevDependencies      map[string]pnpmDependency `yaml:"devDependencies"`
	OptionalDependencies map[string]pnpmDependency `yaml:"optionalDependencies"`
}

type pnpmDependency struct {
	Specifier string `yaml:"specifier"`
	Version   string `yaml:"version"`
}

func (s *Snapshot) jsPNPMConfig(texts map[string]string) []string {
	var config struct {
		Packages  []string  `yaml:"packages"`
		Link      *string   `yaml:"linkWorkspacePackages"`
		Overrides yaml.Node `yaml:"overrides"`
	}
	js := s.js
	text, ok := texts["pnpm-workspace.yaml"]
	if !ok || yaml.Unmarshal([]byte(text), &config) != nil {
		js.workspaceIncomplete = true
		return nil
	}
	link := ""
	if config.Link != nil {
		link = *config.Link
	}
	if s.isFile[".npmrc"] {
		text, ok := texts[".npmrc"]
		js.workspaceIncomplete = !ok
		for line := range strings.SplitSeq(text, "\n") {
			name, value, _ := strings.Cut(line, "=")
			if strings.TrimSpace(name) != "link-workspace-packages" {
				continue
			}
			value = strings.TrimSpace(value)
			if link != "" && link != value {
				link = "ambiguous"
			} else {
				link = value
			}
		}
	}
	switch link {
	case "true", "deep":
		js.pnpmLinks = true
	case "", "false":
	default:
		js.workspaceIncomplete = true
	}
	if config.Overrides.Kind != 0 || s.isFile[".pnpmfile.cjs"] || s.isFile[".pnpmfile.mjs"] {
		js.workspaceIncomplete = true
	}
	if s.isFile["pnpm-lock.yaml"] {
		if text, ok := texts["pnpm-lock.yaml"]; ok {
			js.pnpmImporters = readPNPMImporters(text)
		}
		js.pnpmHasLock = true
	}
	if config.Packages == nil {
		return []string{"**"}
	}
	return config.Packages
}

func readPNPMImporters(text string) map[string]*pnpmImporter {
	decoder := yaml.NewDecoder(strings.NewReader(text))
	importers := make(map[string]*pnpmImporter)
	for {
		var lock struct {
			Importers map[string]struct {
				pnpmImporter               `yaml:",inline"`
				ConfigDependencies         yaml.Node `yaml:"configDependencies"`
				PackageManagerDependencies yaml.Node `yaml:"packageManagerDependencies"`
			} `yaml:"importers"`
		}
		if err := decoder.Decode(&lock); err == io.EOF {
			return importers
		} else if err != nil {
			return nil
		}
		for dir, entry := range lock.Importers {
			importer := entry.pnpmImporter
			// The boot document can share the root key with the project
			// document. Its config and package manager dependencies are
			// separate from the project's dependency groups.
			if importer.Dependencies == nil && importer.DevDependencies == nil && importer.OptionalDependencies == nil &&
				(entry.ConfigDependencies.Kind != 0 || entry.PackageManagerDependencies.Kind != 0) {
				continue
			}
			previous, seen := importers[dir]
			if !seen {
				importers[dir] = &importer
			} else if previous == nil || !maps.Equal(previous.Dependencies, importer.Dependencies) ||
				!maps.Equal(previous.DevDependencies, importer.DevDependencies) ||
				!maps.Equal(previous.OptionalDependencies, importer.OptionalDependencies) {
				// Keep a nil entry so a later document cannot restore it.
				importers[dir] = nil
			}
		}
	}
}

func (s *Snapshot) jsPNPMLink(dir, name string) (string, jsWorkspaceLink) {
	js := s.js
	candidate, member := js.workspace[name]
	for d := dir; ; d = path.Dir(d) {
		if pj, exists := js.packages[d]; exists {
			if pj == nil {
				return "", jsLinkUnverified
			}
			var dep string
			var declared bool
			// Optional dependencies override dependencies of the same name.
			for _, deps := range []map[string]string{pj.Deps[3], pj.Deps[0], pj.Deps[1], pj.Deps[2]} {
				if dep, declared = deps[name]; declared {
					break
				}
			}
			if declared {
				local, workspace := strings.CutPrefix(dep, "workspace:")
				if !member && !workspace {
					return "", jsLinkUnrelated
				}
				if !js.workspaceDirs[d] || js.workspaceIncomplete {
					return "", jsLinkUnverified
				}
				if js.pnpmHasLock {
					importer := js.pnpmImporters[d]
					if importer == nil {
						return "", jsLinkUnverified
					}
					for _, deps := range []map[string]pnpmDependency{importer.OptionalDependencies, importer.Dependencies, importer.DevDependencies} {
						if locked, exists := deps[name]; exists {
							ref, link := strings.CutPrefix(locked.Version, "link:")
							p := jsConfigPath(d, ref)
							if locked.Specifier == dep && link && js.workspaceDirs[p] && js.packages[p] != nil {
								return p, jsLinkKnown
							}
							return "", jsLinkUnverified
						}
					}
					return "", jsLinkUnverified
				}
				if workspace {
					return s.jsPNPMWorkspaceProtocol(d, candidate, local)
				}
				if pj := js.packages[candidate]; js.pnpmLinks && pj != nil && jsSatisfiesVersion(pj.Version, dep) {
					return candidate, jsLinkKnown
				}
				return "", jsLinkUnverified
			}
		}
		if d == "." {
			break
		}
	}
	if member {
		return "", jsLinkUnverified
	}
	return "", jsLinkUnrelated
}

func (s *Snapshot) jsPNPMWorkspaceProtocol(importer, candidate, value string) (string, jsWorkspaceLink) {
	js := s.js
	if jsRelative(value) {
		dir := jsConfigPath(importer, value)
		if js.workspaceDirs[dir] && js.packages[dir] != nil {
			return dir, jsLinkKnown
		}
		return "", jsLinkUnverified
	}
	if at := strings.LastIndex(value, "@"); at > 0 {
		candidate, value = js.workspace[value[:at]], value[at+1:]
	}
	if pj := js.packages[candidate]; pj != nil {
		switch value {
		case "", "*", "^", "~":
			return candidate, jsLinkKnown
		}
		if jsSatisfiesVersion(pj.Version, value) {
			return candidate, jsLinkKnown
		}
	}
	return "", jsLinkUnverified
}

var jsReleaseVersion = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func jsParseRelease(value string) ([3]uint64, bool) {
	var version [3]uint64
	m := jsReleaseVersion.FindStringSubmatch(value)
	if m == nil {
		return version, false
	}
	for i, number := range m[1:] {
		v, err := strconv.ParseUint(number, 10, 53)
		if err != nil {
			return version, false
		}
		version[i] = v
	}
	return version, true
}

// jsSatisfiesVersion proves matches for stable full releases and common
// ranges. Unsupported range syntax cannot establish a workspace link.
func jsSatisfiesVersion(version, constraint string) bool {
	v, ok := jsParseRelease(version)
	if !ok {
		return false
	}
	constraint = strings.TrimSpace(constraint)
	if constraint == "*" {
		return true
	}
	if constraint == "" {
		return false
	}
	op := constraint[0]
	if op == '^' || op == '~' || op == '=' {
		constraint = strings.TrimSpace(constraint[1:])
	}
	base, ok := jsParseRelease(constraint)
	if !ok {
		return false
	}
	if op != '^' && op != '~' {
		return v == base
	}
	floor := false
	for i, part := range v {
		if part != base[i] {
			floor = part > base[i]
			break
		}
	}
	if !floor && v != base {
		return false
	}
	if op == '~' || base[0] == 0 {
		if base[0] == 0 && base[1] == 0 && op == '^' {
			return v == base
		}
		return v[0] == base[0] && v[1] == base[1]
	}
	return v[0] == base[0]
}
