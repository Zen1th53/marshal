package marshal

import (
	"path"
	"strings"
)

// ReservedPath identifies governance, policy, CI and agent instruction files.
// These files need separate operator consent even when included in task scope.
func ReservedPath(name string) bool {
	name = strings.ToLower(name)
	for _, dir := range []string{".marshal", ".marshal-extreme", ".github", ".agents", ".claude", ".codex", ".gemini", ".cursor", "policy", "policies", ".circleci", ".buildkite"} {
		if name == dir || strings.HasPrefix(name, dir+"/") {
			return true
		}
	}
	base := path.Base(name)
	switch base {
	case "agents.md", "claude.md", "gemini.md", "instructions.md", "skill.md", "copilot-instructions.md", ".cursorrules", ".clinerules", ".gitlab-ci.yml", "jenkinsfile", "azure-pipelines.yml", ".travis.yml":
		return true
	}
	return strings.HasSuffix(base, ".instructions.md") || strings.HasPrefix(base, "policy.")
}

// UnnamedOrderOnly reports names an order given without files never takes:
// configuration that an agent CLI, editor, Git hook, package manager or
// shell loads and runs when the owner or the Marshal chat next works in the
// project. An order may still name them.
func UnnamedOrderOnly(name string) bool {
	switch strings.ToLower(name) {
	case ".mcp.json", "opencode.json", "opencode.jsonc", ".opencode", ".vscode", ".idea",
		".husky", ".githooks", ".envrc", ".env", ".gitmodules", ".gitattributes", ".gemini", ".agents", ".agent",
		".pre-commit-config.yaml", "lefthook.yml", "lefthook.yaml", ".lefthook.yml", ".devcontainer", ".npmrc", ".yarnrc.yml":
		return true
	}
	return false
}

// OpenScopeExcluded reports whether a path is outside the scope of an order
// given without files (Task.OpenScope): a reserved or tool-configuration
// name at the top level (ReservedPath, UnnamedOrderOnly), and, in any
// folder, MARSHAL's state, Git's folder, an agent's settings folder, an
// agent instruction file or a tool-configuration name. A worker's unreviewed
// merge must not plant what the next chat or tool session reads as
// instructions or runs: src/CLAUDE.md and pkg/.mcp.json count as much as the
// ones at the top. Ordinary files in folders (src/policy.go) stay in scope.
func OpenScopeExcluded(name string) bool {
	lower := strings.ToLower(name)
	parts := strings.Split(lower, "/")
	if ReservedPath(parts[0]) {
		return true
	}
	for _, part := range parts {
		switch part {
		case ".git", ".marshal", ".marshal-extreme", ".github", ".claude", ".codex", ".cursor", ".circleci", ".buildkite":
			return true
		}
		if UnnamedOrderOnly(part) {
			return true
		}
	}
	switch base := parts[len(parts)-1]; base {
	case "agents.md", "claude.md", "gemini.md", "copilot-instructions.md", ".cursorrules", ".clinerules":
		return true
	default:
		return strings.HasSuffix(base, ".instructions.md")
	}
}
