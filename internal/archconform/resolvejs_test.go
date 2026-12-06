package archconform

import "testing"

// jsTargets extracts one file of an in-memory tree and returns each import
// site's spec mapped to what it resolved to.
func jsTargets(t *testing.T, files map[string]string, file string) map[string]string {
	t.Helper()
	snap, err := NewSnapshot(memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	facts := snap.ExtractFile(file, files[file], ExtractOptions{})
	out := map[string]string{}
	for _, im := range facts.Imports {
		switch {
		case im.Target != "":
			out[im.Spec] = im.Target
		case im.Unknown != "":
			out[im.Spec] = "?" + im.Unknown
		case im.External:
			out[im.Spec] = "external"
		default:
			out[im.Spec] = "-"
		}
	}
	return out
}

func wantTargets(t *testing.T, got, want map[string]string) {
	t.Helper()
	for spec, w := range want {
		if got[spec] != w {
			t.Errorf("%s -> %q, want %q (all: %v)", spec, got[spec], w, got)
		}
	}
}

// require('..') and require('.') name a directory relative to the file.
func TestJSBareDotSpecifier(t *testing.T) {
	files := map[string]string{
		"index.js":         "module.exports = 1\n",
		"lib/index.js":     "module.exports = 2\n",
		"test/app.js":      "const e = require('..')\n",
		"lib/sub/x.js":     "const a = require('.')\nconst b = require('..')\n",
		"lib/sub/index.js": "",
	}
	wantTargets(t, jsTargets(t, files, "test/app.js"), map[string]string{"..": "index.js"})
	wantTargets(t, jsTargets(t, files, "lib/sub/x.js"), map[string]string{".": "lib/sub/index.js", "..": "lib/index.js"})
}

// tsconfig paths from the nearest config, through an extends chain, with
// baseUrl; a matched key that names nothing is an unresolved alias.
func TestJSTsconfigPathsNearestAndExtends(t *testing.T) {
	files := map[string]string{
		"tsconfig.base.json":          `{"compilerOptions": {"baseUrl": ".", "paths": {"@app/*": ["src/app/*"], "gone": ["nowhere"]}}}`,
		"tsconfig.json":               `{"extends": "./tsconfig.base", /* comment */ "compilerOptions": {},}`,
		"src/app/util/index.ts":       "",
		"src/lib.ts":                  "",
		"src/main.ts":                 "import a from '@app/util'\nimport b from 'src/lib'\nimport c from 'gone'\nimport d from 'lodash'\n",
		"ext/copilot/tsconfig.json":   `{"compilerOptions": {"paths": {"vscode": ["./shims/vscode.ts"]}}}`,
		"ext/copilot/shims/vscode.ts": "",
		"ext/copilot/.dev/x/main.ts":  "import * as v from 'vscode'\n",
		"ext/other/a.ts":              "import * as v from 'vscode'\n",
	}
	wantTargets(t, jsTargets(t, files, "src/main.ts"), map[string]string{
		"@app/util": "src/app/util/index.ts", "src/lib": "src/lib.ts", "gone": "?unresolved_alias", "lodash": "external",
	})
	wantTargets(t, jsTargets(t, files, "ext/copilot/.dev/x/main.ts"), map[string]string{"vscode": "ext/copilot/shims/vscode.ts"})
	wantTargets(t, jsTargets(t, files, "ext/other/a.ts"), map[string]string{"vscode": "external"})
}

// Workspace packages resolve declared entry points and real subpaths. An
// output-only entry can be traced through the package’s compiler options.
func TestJSWorkspacePackages(t *testing.T) {
	files := map[string]string{
		"package.json":                  `{"workspaces": ["packages/*"]}`,
		"packages/common/package.json":  `{"name": "@x/common", "main": "dist/index.js", "types": "dist/index.d.ts"}`,
		"packages/common/tsconfig.json": `{"compilerOptions":{"rootDir":"src","outDir":"dist"}}`,
		"packages/common/src/index.ts":  "",
		"packages/common/src/deep/a.ts": "",
		"packages/core/package.json":    `{"name": "@x/core", "exports": {".": {"types": "./lib/main.d.ts", "default": "./lib/main.js"}}}`,
		"packages/core/src/main.ts":     "",
		"packages/core/tsconfig.json":   `{"compilerOptions":{"rootDir":"src","outDir":"lib"}}`,
		"app/tsconfig.json":             `{"compilerOptions":{"moduleResolution":"bundler"}}`,
		"packages/plain/package.json":   `{"name": "plain"}`,
		"packages/plain/index.js":       "",
		"packages/unbuilt/package.json": `{"name": "unbuilt", "main": "out/x.js"}`,
		"app/a.ts":                      "import '@x/common'\nimport '@x/common/deep/a'\nimport '@x/core'\nimport 'plain'\nimport 'unbuilt'\n",
	}
	wantTargets(t, jsTargets(t, files, "app/a.ts"), map[string]string{
		"@x/common": "packages/common/src/index.ts", "@x/common/deep/a": "?workspace_entry_unbuilt",
		"@x/core": "packages/core/src/main.ts", "plain": "packages/plain/index.js", "unbuilt": "?workspace_entry_unbuilt",
	})
	pnpm := map[string]string{
		"pnpm-workspace.yaml": "packages:\n  - 'libs/*'\n  - app\n  - tool\n",
		"libs/a/package.json": `{"name": "a"}`,
		"libs/a/index.ts":     "",
		"app/package.json":    `{"dependencies": {"a": "^1.0.0"}}`,
		"app/x.ts":            "import 'a'\n",
		"tool/package.json":   `{"dependencies": {"a": "workspace:*"}}`,
		"tool/x.ts":           "import 'a'\n",
	}
	wantTargets(t, jsTargets(t, pnpm, "app/x.ts"), map[string]string{"a": "?workspace_link_unverified"})
	wantTargets(t, jsTargets(t, pnpm, "tool/x.ts"), map[string]string{"a": "libs/a/index.ts"})
}

// "./x.js" names x.d.ts or x.ts before x.js itself, as the compiler does.
func TestJSDeclarationBeforeJavaScript(t *testing.T) {
	files := map[string]string{
		"lib/marked.js":   "",
		"lib/marked.d.ts": "",
		"lib/gen.mjs":     "",
		"lib/gen.d.mts":   "",
		"lib/plain.js":    "",
		"a.ts":            "import './lib/marked.js'\nimport './lib/gen.mjs'\nimport './lib/plain.js'\n",
	}
	wantTargets(t, jsTargets(t, files, "a.ts"), map[string]string{
		"./lib/marked.js": "lib/marked.d.ts", "./lib/gen.mjs": "lib/gen.d.mts", "./lib/plain.js": "lib/plain.js",
	})
}

// A config whose module kind is an ES one (no moduleResolution) resolves
// bare names the classic way: a file of that name here or in a directory
// above.
func TestJSClassicResolution(t *testing.T) {
	files := map[string]string{
		"base.json":         `{"compilerOptions": {"module": "commonjs"}}`,
		"nb/tsconfig.json":  `{"extends": "../base.json", "compilerOptions": {"module": "es2020"}}`,
		"nb/katex.ts":       "import { render } from 'katex'\nimport 'shared'\nimport 'lodash'\n",
		"shared.d.ts":       "",
		"cjs/tsconfig.json": `{"extends": "../base.json"}`,
		"cjs/katex.ts":      "import 'katex'\n",
	}
	wantTargets(t, jsTargets(t, files, "nb/katex.ts"), map[string]string{"katex": "nb/katex.ts", "shared": "shared.d.ts", "lodash": "external"})
	wantTargets(t, jsTargets(t, files, "cjs/katex.ts"), map[string]string{"katex": "external"})
}

// require.resolve and template literals are read; a computed name is a
// counted unknown; a declaration named require is no import.
func TestJSExtraSites(t *testing.T) {
	files := map[string]string{
		"lib/a.js": "",
		"lib/b.js": "",
		"x.js": "const p = require.resolve('./lib/a')\n" +
			"const b = require(`./lib/b`)\n" +
			"const c = import(`./lib/${name}`)\n" +
			"const d = require(name)\n" +
			"const e = obj.require(name)\n" +
			"function require(id) { return id }\n" +
			"const s = 'require(nothing)'\n",
		"y.d.ts": "declare function require(id: string): any;\ninterface R { require(id: string): any }\n",
	}
	got := jsTargets(t, files, "x.js")
	wantTargets(t, got, map[string]string{
		"./lib/a": "lib/a.js", "./lib/b": "lib/b.js", "`./lib/${name}`": "?dynamic_import", "name": "?dynamic_import",
	})
	if len(got) != 4 {
		t.Fatalf("sites = %v", got)
	}
	if got := jsTargets(t, files, "y.d.ts"); len(got) != 0 {
		t.Fatalf("declaration sites = %v", got)
	}
}

// "#name" resolves through the nearest package.json "imports" under
// node16 or bundler resolution, conditions in key order.
func TestJSPackageImportsMap(t *testing.T) {
	files := map[string]string{
		"pkg/package.json":  `{"imports": {"#util": {"types": "./src/util.ts", "default": "./dist/util.js"}, "#lib/*": "./src/lib/*.js", "#gone": "./nowhere.js"}}`,
		"pkg/tsconfig.json": `{"compilerOptions": {"module": "nodenext"}}`,
		"pkg/src/util.ts":   "",
		"pkg/src/lib/a.ts":  "",
		"pkg/src/main.ts":   "import '#util'\nimport '#lib/a'\nimport '#gone'\nimport '#other'\n",
		"old/package.json":  `{"imports": {"#util": "./util.js"}}`,
		"old/util.js":       "",
		"old/tsconfig.json": `{"compilerOptions": {"module": "commonjs"}}`,
		"old/main.ts":       "import '#util'\n",
	}
	wantTargets(t, jsTargets(t, files, "pkg/src/main.ts"), map[string]string{
		"#util": "pkg/src/util.ts", "#lib/a": "pkg/src/lib/a.ts", "#gone": "?unresolved_alias", "#other": "external",
	})
	wantTargets(t, jsTargets(t, files, "old/main.ts"), map[string]string{"#util": "?unresolved_alias"})
}

func TestJSExternalWithoutRepositoryEvidence(t *testing.T) {
	// Nest's Babel sample imports rxjs. Copilot's vscode shim does not
	// apply to sibling extensions.
	files := map[string]string{
		"package.json":                               `{"imports":{"#local/*":"./src/*.js"}}`,
		"sample/09-babel-example/jsconfig.json":      `{"compilerOptions":{"target":"ES6"}}`,
		"sample/09-babel-example/src/main.js":        "import 'rxjs'\nimport 'stream'\nimport 'node:assert'\nimport 'https://example.org/mod.js'\nimport '#unmapped'\nimport '#local/missing'\nimport 'src/unmapped'\n",
		"src/other.ts":                               "",
		"extensions/copilot/tsconfig.json":           `{"compilerOptions":{"paths":{"vscode":["./shim.ts"],"missing/*":["./src/*"]}}}`,
		"extensions/copilot/shim.ts":                 "",
		"extensions/copilot/src/a.ts":                "import 'missing/api'\n",
		"extensions/json-language-features/index.ts": "import 'vscode'\n",
		"sample/06-mongoose/package.json":            `{"name":"mongoose","dependencies":{"mongoose":"9.0.0"}}`,
		"sample/06-mongoose/src/cat.schema.ts":       "import { Schema } from 'mongoose';\n",
	}
	wantTargets(t, jsTargets(t, files, "sample/09-babel-example/src/main.js"), map[string]string{
		"rxjs": "external", "stream": "external", "node:assert": "external", "https://example.org/mod.js": "external",
		"#unmapped": "external", "#local/missing": "?unresolved_alias", "src/unmapped": "external",
	})
	wantTargets(t, jsTargets(t, files, "extensions/json-language-features/index.ts"), map[string]string{"vscode": "external"})
	wantTargets(t, jsTargets(t, files, "sample/06-mongoose/src/cat.schema.ts"), map[string]string{"mongoose": "external"})
	wantTargets(t, jsTargets(t, files, "extensions/copilot/src/a.ts"), map[string]string{"missing/api": "?unresolved_alias"})
}
