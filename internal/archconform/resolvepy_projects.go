package archconform

import (
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"
)

type pyWorkspace struct {
	Members []string
	Exclude []string
}

type pyHatchEnvironment struct {
	Workspace struct {
		Members []any
		Exclude []string
	}
}

func pyHatchWorkspace(envs map[string]pyHatchEnvironment) pyWorkspace {
	selected := envs["default"].Workspace
	if len(selected.Members) == 0 {
		for _, env := range envs {
			if len(env.Workspace.Members) == 0 {
				continue
			}
			if len(selected.Members) != 0 {
				// Without a default, several distinct environments do not
				// establish one shared search path for this project.
				return pyWorkspace{}
			}
			selected = env.Workspace
		}
	}
	workspace := pyWorkspace{Exclude: selected.Exclude}
	for _, member := range selected.Members {
		switch entry := member.(type) {
		case string:
			workspace.Members = append(workspace.Members, entry)
		case map[string]any:
			if dir, ok := entry["path"].(string); ok {
				workspace.Members = append(workspace.Members, dir)
			}
		}
	}
	return workspace
}

// A repository path may leave an individual project, but cannot leave the
// snapshot. All metadata paths are relative to the project declaring them.
func pyRepositoryPath(base, rel string) string {
	if rel == "" || path.IsAbs(rel) || strings.ContainsAny(rel, "\x00\\") {
		return ""
	}
	dir := path.Join(base, rel)
	if dir == ".." || strings.HasPrefix(dir, "../") {
		return ""
	}
	return dir
}

func pyLocalRequirement(requirement string) string {
	if strings.Contains(requirement, ";") {
		return ""
	}
	_, location, named := strings.Cut(requirement, "@")
	if !named {
		location = requirement
	}
	location = strings.TrimSpace(location)
	for _, prefix := range []string{"file:///${PROJECT_ROOT}/", "{root:uri}/"} {
		if rel, ok := strings.CutPrefix(location, prefix); ok {
			decoded, err := url.PathUnescape(rel)
			if err == nil {
				return decoded
			}
			return ""
		}
	}
	if strings.HasPrefix(location, "./") || strings.HasPrefix(location, "../") {
		return location
	}
	return ""
}

func pyWorkspaceMatch(pattern, relative string) bool {
	parts := strings.Split(path.Clean(pattern), "/")
	names := strings.Split(relative, "/")
	// The table tracks whether each relative prefix matches the pattern so
	// far. A globstar consumes zero or more complete path components.
	matched := make([]bool, len(names)+1)
	matched[0] = true
	for _, part := range parts {
		if part == "**" {
			for i := 1; i < len(matched); i++ {
				matched[i] = matched[i] || matched[i-1]
			}
			continue
		}
		for i := len(names); i > 0; i-- {
			ok, _ := path.Match(part, names[i-1])
			matched[i] = matched[i-1] && ok
		}
		matched[0] = false
	}
	return matched[len(names)]
}

func (s *Snapshot) pyLinkProjects() {
	projects := s.py.projects
	links := make(map[*pyProject][]*pyProject)
	for _, project := range projects {
		for _, rel := range project.dependencies {
			if dep := projects[pyRepositoryPath(project.dir, rel)]; dep != nil {
				links[project] = append(links[project], dep)
			}
		}
		prefix := project.dir + "/"
		if project.dir == "." {
			prefix = ""
		}
		for _, workspace := range project.workspaces {
			if len(workspace.Members) == 0 {
				continue
			}
			for dir, member := range projects {
				rel, inside := strings.CutPrefix(dir, prefix)
				if member == project || !inside || !s.isFile[path.Join(dir, "pyproject.toml")] {
					continue
				}
				included := slices.ContainsFunc(workspace.Members, func(p string) bool { return pyWorkspaceMatch(p, rel) })
				excluded := slices.ContainsFunc(workspace.Exclude, func(p string) bool { return pyWorkspaceMatch(p, rel) })
				if included && !excluded {
					links[project] = append(links[project], member)
					links[member] = append(links[member], project)
				}
			}
		}
	}
	for project, direct := range links {
		seen := map[*pyProject]bool{project: true}
		queue := slices.Clone(direct)
		for len(queue) > 0 {
			dep := queue[0]
			queue = queue[1:]
			if seen[dep] {
				continue
			}
			seen[dep] = true
			project.installed = append(project.installed, dep.pyInstallRoots()...)
			queue = append(queue, links[dep]...)
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(s.py.testConfigs)) {
		cfg := s.py.testConfigs[dir]
		for _, entry := range cfg.paths {
			member := projects[s.py.owners[entry]]
			if member == nil || member.dir == dir || s.py.owner(dir) == member.dir {
				continue
			}
			if entry == member.dir || slices.ContainsFunc(member.roots, func(r pySearchRoot) bool { return r.dir == entry }) {
				member.sharedTest = append(member.sharedTest, cfg.paths...)
			}
		}
	}
}

func (p *pyProject) pyInstallRoots() []pySearchRoot {
	if len(p.declared) != 0 {
		return p.declared
	}
	if len(p.roots) > 1 {
		// The project's working directory is normally available to its own
		// files. Installation exposes the distribution's source layout.
		if other := slices.DeleteFunc(slices.Clone(p.roots), func(r pySearchRoot) bool {
			return r.dir == p.dir && r.name == ""
		}); len(other) > 0 {
			return other
		}
	}
	return p.roots
}
