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

func (p *pyProject) readWorkspace(raw any) {
	view := pyTOMLView{raw: raw}
	workspace := pyWorkspace{Members: view.strings("members"), Exclude: view.strings("exclude")}
	p.addWorkspace(workspace, view.opaque)
}

func (p *pyProject) readHatchWorkspace(raw any) {
	if raw == nil {
		return
	}
	envs, ok := raw.(*pyTOMLTable)
	if !ok {
		p.opaqueWorkspace = true
		return
	}
	read := func(raw any) (pyWorkspace, bool) {
		env := pyTOMLView{raw: raw}
		view := pyTOMLView{raw: env.get("workspace")}
		workspace := pyWorkspace{Exclude: view.strings("exclude")}
		for _, entry := range view.array("members") {
			switch member := entry.(type) {
			case string:
				workspace.Members = append(workspace.Members, member)
			case *pyTOMLTable:
				path := pyTOMLView{raw: member}
				if dir := path.string("path"); dir != "" {
					workspace.Members = append(workspace.Members, dir)
				} else {
					view.opaque = true
				}
			default:
				view.opaque = true
			}
		}
		return workspace, env.opaque || view.opaque
	}
	if workspace, opaque := read(envs.fields["default"]); len(workspace.Members) != 0 || opaque {
		p.addWorkspace(workspace, opaque)
		return
	}
	var selected pyWorkspace
	var ambiguous bool
	for name, env := range envs.fields {
		if name == "default" {
			continue
		}
		workspace, opaque := read(env)
		ambiguous = ambiguous || opaque
		if len(workspace.Members) == 0 {
			continue
		}
		if len(selected.Members) != 0 {
			ambiguous = true
			break
		}
		selected = workspace
	}
	p.addWorkspace(selected, ambiguous)
}

func (p *pyProject) addWorkspace(workspace pyWorkspace, opaque bool) {
	for _, patterns := range [][]string{workspace.Members, workspace.Exclude} {
		for _, pattern := range patterns {
			_, err := path.Match(pattern, "")
			opaque = opaque || err != nil || pattern == "" || path.IsAbs(pattern) ||
				path.Clean(pattern) == ".." || strings.HasPrefix(path.Clean(pattern), "../")
		}
	}
	if opaque {
		p.opaqueWorkspace = true
	} else if len(workspace.Members) > 0 {
		p.workspaces = append(p.workspaces, workspace)
	}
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
		s.py.hasOpaqueWorkspace = s.py.hasOpaqueWorkspace || project.opaqueWorkspace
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
			if dep.opaqueRoots || dep.opaqueDependencies || dep.opaqueWorkspace || len(dep.opaqueNames) != 0 {
				project.linkedOpaque = append(project.linkedOpaque, dep)
			}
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

func (p *pyProject) addOpaqueName(name string) {
	if name == "" {
		return
	}
	if p.opaqueNames == nil {
		p.opaqueNames = map[string]bool{}
	}
	p.opaqueNames[name] = true
}

func (py *pyIndex) metadataMayExpose(p *pyProject, cfg pyTestConfig, name string) bool {
	owners := py.potential[name]
	mayExpose := func(project *pyProject) bool {
		return project.opaqueNames[name] ||
			len(owners) > 0 && project.opaqueDependencies ||
			project.opaqueRoots && slices.Contains(owners, project.dir)
	}
	if mayExpose(p) || cfg.opaque && len(owners) > 0 {
		return true
	}
	for _, dep := range p.linkedOpaque {
		if mayExpose(dep) || dep.opaqueWorkspace && pyWorkspaceContains(owners, dep.dir) {
			return true
		}
	}
	if len(owners) != 0 && py.hasOpaqueWorkspace {
		for dir := p.dir; ; dir = path.Dir(dir) {
			if workspace := py.projects[dir]; workspace != nil && workspace.opaqueWorkspace && pyWorkspaceContains(owners, dir) {
				return true
			}
			if dir == "." {
				break
			}
		}
	}
	return false
}

func pyWorkspaceContains(owners []string, dir string) bool {
	if dir == "." {
		return len(owners) > 0
	}
	for _, owner := range owners {
		if owner == dir || strings.HasPrefix(owner, dir+"/") {
			return true
		}
	}
	return false
}
