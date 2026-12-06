package archconform

import "strings"

// A setup script can supply a root through a literal argument to a directly
// imported setuptools setup function. Computed configuration is opaque.
func pySetupScriptRoot(text string) (root string, found, opaque bool) {
	if !strings.Contains(text, "setuptools") {
		return "", false, false
	}
	text, problem := pySourceText("setup.py", text)
	if problem != nil {
		return "", false, true
	}
	tokens, imports, why := pyParseImports(text)
	if why != "" {
		return "", false, true
	}
	facts := pyScanModule(text, tokens, imports)
	bindings := map[string]string{}
	var args pyArgument
	called := false
	for _, stmt := range facts.statements {
		if imp := stmt.imported; imp != nil {
			for _, alias := range imp.names {
				name := alias.binding()
				if len(facts.bindings[name]) != 1 || len(facts.bindings["*"]) != 0 {
					continue
				}
				switch {
				case !imp.from && alias.name == "setuptools":
					bindings[name] = "setuptools"
				case imp.from && imp.level == 0 && imp.module == "setuptools" && alias.name == "setup":
					bindings[name] = "setuptools.setup"
				}
			}
			continue
		}
		fn, arguments, ok := pyCall(tokens, stmt.span)
		if !ok || pyQualifiedName(text, tokens, fn, bindings) != "setuptools.setup" {
			continue
		}
		if called {
			return "", false, true
		}
		args, called = arguments, true
	}
	if !called {
		return "", false, false
	}
	var dirs pyArgument
	for arg := range pyParts(tokens, args, ',') {
		if arg.end-arg.start < 3 || pyWordAt(text, tokens, arg.start) == "" ||
			tokens[arg.start+1].kind != '=' || pyEquals(tokens, arg.start+1, arg.end) {
			return "", false, true
		}
		if tokens[arg.start].text(text) == "package_dir" {
			if !dirs.empty() {
				return "", false, true
			}
			dirs = pyArgument{arg.start + 2, arg.end}.unwrapped(tokens)
		}
	}
	if dirs.empty() {
		return "", false, false
	}
	if tokens[dirs.start].kind != '{' || tokens[dirs.start].match != dirs.end-1 {
		return "", false, true
	}
	for pair := range pyParts(tokens, pyArgument{dirs.start + 1, dirs.end - 1}, ',') {
		colon := pyFindToken(tokens, pair, ':')
		if colon == pair.end {
			return "", false, true
		}
		name, ok := pyArgumentString(text, tokens, pyArgument{pair.start, colon})
		if !ok {
			return "", false, true
		}
		if name == "" {
			root, found = pyArgumentString(text, tokens, pyArgument{colon + 1, pair.end})
			if !found {
				return "", false, true
			}
		}
	}
	return root, found, false
}
