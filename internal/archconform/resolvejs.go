package archconform

import (
	"path"
	"strings"
)

// jsIndex is what the tree says about how JavaScript and TypeScript name
// the project's own code beyond relative paths.
type jsIndex struct {
	// aliases are the path alias keys of a root tsconfig.json or
	// jsconfig.json.
	aliases []string
	// roots are the tree's top-level directory names.
	roots map[string]bool
	// configByDir maps a directory to its tsconfig.json or jsconfig.json.
	configByDir map[string]string
	// configs are the effective configs by file.
	configs map[string]*jsConfig
	// projectByFile records which config includes a source file.
	projectByFile map[string]*jsConfig
	// packages are the package.json files by directory.
	packages      map[string]*jsPackageJSON
	packageScopes map[string]string
	// workspace maps a workspace package name to its directory.
	workspace map[string]string
	// workspaceDirs are the directories admitted by the package manager.
	workspaceDirs       map[string]bool
	pnpm                bool
	pnpmLinks           bool
	workspaceIncomplete bool
	pnpmHasLock         bool
	pnpmImporters       map[string]pnpmImporter
}

func (s *Snapshot) readJSIndex() error {
	s.js = &jsIndex{roots: map[string]bool{}}
	var configs []string
	for _, f := range s.files {
		if !s.scope.Holds(f) {
			continue
		}
		if i := strings.IndexByte(f, '/'); i > 0 {
			s.js.roots[f[:i]] = true
		}
		if f == "tsconfig.json" || f == "jsconfig.json" {
			configs = append(configs, f)
		}
	}
	if err := s.readJSConfigs(); err != nil {
		return err
	}
	if err := s.readJSWorkspaces(); err != nil {
		return err
	}
	if len(configs) == 0 || s.read == nil {
		return nil
	}
	texts, err := s.read(configs)
	if err != nil {
		return err
	}
	for _, f := range configs {
		s.js.aliases = append(s.js.aliases, pathAliases(texts[f])...)
	}
	return nil
}

// jsSiteMode distinguishes emitted static imports from explicit calls.
type jsSiteMode uint8

const (
	ReasonJSConfigUnavailable   = "js_project_config_unavailable"
	ReasonJSPackageMetadata     = "package_metadata_unavailable"
	ReasonJSPackageUnavailable  = "js_package_unavailable"
	ReasonJSNonRepositoryTarget = "js_non_repository_target"
)

const (
	jsStatic jsSiteMode = iota
	jsImportCall
	jsRequireCall
)

type jsRequest struct {
	config         *jsConfig
	kind           string
	typed, require bool
}

func (s *Snapshot) jsRequest(file string, mode jsSiteMode) jsRequest {
	config := s.js.projectByFile[file]
	r := jsRequest{config: config, kind: config.kind(), typed: config != nil}
	switch path.Ext(file) {
	case ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		r.typed = true
	}
	if !r.typed {
		r.kind = "node"
	}
	switch {
	case mode == jsRequireCall:
		r.require = true
	case mode == jsImportCall || r.kind == "node" || r.kind == "bundler":
	case r.kind == "node16":
		switch path.Ext(file) {
		case ".mjs", ".mts":
		case ".cjs", ".cts":
			r.require = true
		default:
			_, pj := s.jsPackageScope(path.Dir(file))
			r.require = pj == nil || pj.Type != "module"
		}
	default:
		r.require = r.kind == "node10"
	}
	return r
}

func (r jsRequest) exact() bool {
	return !r.require && (r.kind == "node" || r.kind == "node16")
}

func (r jsRequest) mappedPackages() bool {
	return r.kind == "node" || r.kind == "node16" || r.kind == "bundler"
}

func (r jsRequest) packageExports() bool {
	return r.mappedPackages() && (r.config == nil || r.config.resolveExports == nil || *r.config.resolveExports)
}

func (r jsRequest) condition(key string) bool {
	switch key {
	case "default":
		return true
	case "node":
		return r.kind != "bundler"
	case "types":
		return r.typed
	case "require":
		return r.require
	case "import":
		return !r.require
	}
	return r.config != nil && contains(r.config.customConditions, key)
}

func jsSetTarget(site *Import, target, reason string) {
	if target == "" {
		site.Unknown = reason
		return
	}
	site.Target = target
	language, _ := Language(target)
	site.Asset = language == ""
}

// jsResolve decides what one JavaScript or TypeScript specifier names.
func (s *Snapshot) jsResolve(file, dir string, site *Import, mode jsSiteMode) {
	spec := site.Spec
	r := s.jsRequest(file, mode)
	if c := r.config; c != nil && (c.incomplete || c.moduleSuffixes != nil || jsRelative(spec) && len(c.rootDirs) != 0) {
		site.Unknown = ReasonJSConfigUnavailable
		return
	}
	if jsRelative(spec) {
		var target string
		if !r.exact() || spec != "." && spec != ".." && !strings.HasSuffix(spec, "/") {
			target, _ = s.jsPath(path.Join(dir, spec), r)
		}
		jsSetTarget(site, target, ReasonMissingTarget)
		return
	}
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || strings.Contains(strings.SplitN(spec, "/", 2)[0], ":") {
		site.Unknown = ReasonJSNonRepositoryTarget
		return
	}
	target, matched, ok := s.jsByConfig(r, spec)
	if !ok && r.config.classic() {
		target, ok = s.jsClassic(dir, spec)
	}
	if ok {
		jsSetTarget(site, target, ReasonUnresolvedAlias)
		return
	}
	if strings.HasPrefix(spec, "#") {
		target, reason := s.jsImportsMap(dir, spec, r)
		jsSetTarget(site, target, reason)
		return
	}
	if jsNodeBuiltin(spec) {
		site.Unknown = ReasonJSNonRepositoryTarget
		return
	}
	if strings.HasSuffix(spec, "/") {
		site.Unknown = ReasonUnresolvedAlias
		return
	}
	name, sub := jsPackageName(spec)
	scope, pj := s.jsPackageScope(dir)
	if scope != "" && pj == nil {
		site.Unknown = ReasonJSPackageMetadata
		return
	}
	if pj != nil && pj.Name == name && pj.exports != nil && r.packageExports() {
		target, reason := s.jsPackageExport(scope, pj, sub, r)
		jsSetTarget(site, target, reason)
		return
	}
	if target, reason := s.jsWorkspace(file, name, sub, r); target != "" || reason != "" {
		jsSetTarget(site, target, reason)
		return
	}
	if matched {
		site.Unknown = ReasonUnresolvedAlias
		return
	}
	for _, alias := range s.js.aliases {
		if prefix, wild := strings.CutSuffix(alias, "*"); wild && prefix != "" && strings.HasPrefix(spec, prefix) || !wild && spec == alias {
			site.Unknown = ReasonUnresolvedAlias
			return
		}
	}
	if first, _, nested := strings.Cut(spec, "/"); nested && s.js.roots[first] {
		site.Unknown = ReasonUnresolvedAlias
		return
	}
	site.Unknown = ReasonJSPackageUnavailable
}

// jsRelative reports whether a specifier names a path relative to the
// importing file: "./x", "../x", and the bare "." and ".." (a directory).
func jsRelative(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// Node resolves these built-ins ahead of packages of the same name.
// Built-ins that require a node: prefix are handled as scheme specifiers.
func jsNodeBuiltin(spec string) bool {
	switch spec {
	case "assert", "assert/strict", "async_hooks", "buffer", "child_process", "cluster",
		"console", "constants", "crypto", "dgram", "diagnostics_channel", "dns", "dns/promises",
		"domain", "events", "fs", "fs/promises", "http", "http2", "https", "inspector",
		"inspector/promises", "module", "net", "os", "path", "path/posix", "path/win32",
		"perf_hooks", "process", "punycode", "querystring", "readline", "readline/promises",
		"repl", "stream", "stream/consumers", "stream/promises", "stream/web", "string_decoder",
		"sys", "timers", "timers/promises", "tls", "trace_events", "tty", "url", "util",
		"util/types", "v8", "vm", "wasi", "worker_threads", "zlib":
		return true
	}
	return false
}
