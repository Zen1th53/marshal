package archconform

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestJSReviewWorkspaceExports(t *testing.T) {
	files := map[string]string{
		"package.json":            `{"workspaces":["packages/*"]}`,
		"packages/p/package.json": `{"name":"p","exports":{".":{"default":"./default.js","import":"./esm.js"},"./api":"./public.js"}}`,
		"packages/p/default.js":   "",
		"packages/p/esm.js":       "",
		"packages/p/public.js":    "",
		"packages/p/private.js":   "",
		"app.mjs":                 "import 'p'\nimport 'p/api'\nimport 'p/private.js'\n",
	}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{
		"p": "packages/p/default.js", "p/api": "packages/p/public.js", "p/private.js": "?package_subpath_not_exported",
	})
}

func TestJSReviewImportConditions(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"module":"nodenext"}}`,
		"package.json":  `{"imports":{"#driver":{"require":"./cjs.cjs","import":"./esm.mjs"}}}`,
		"app.mts":       "import '#driver'\n",
		"cjs.cjs":       "",
		"esm.mjs":       "",
	}
	wantTargets(t, jsTargets(t, files, "app.mts"), map[string]string{"#driver": "esm.mjs"})
	files["app.cts"] = "import '#driver'\nimport('#driver')\n"
	snap, err := NewSnapshot(memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	sites := snap.ExtractFile("app.cts", files["app.cts"], ExtractOptions{}).Imports
	if len(sites) != 2 || sites[0].Line != 1 || sites[0].Target != "cjs.cjs" ||
		sites[1].Line != 2 || sites[1].Target != "esm.mjs" {
		t.Fatalf("request conditions were not selected per site: %+v", sites)
	}
}

func TestJSReviewESMDirectory(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"module":"nodenext"}}`,
		"app.mts":       "import './lib'\n",
		"lib/index.ts":  "",
	}
	wantTargets(t, jsTargets(t, files, "app.mts"), map[string]string{"./lib": "?missing_target"})
}

func TestJSReviewNodeJavaScript(t *testing.T) {
	files := map[string]string{"app.mjs": "import './lib.js'\n", "lib.js": "", "lib.ts": ""}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{"./lib.js": "lib.js"})
}

func TestJSReviewSelfReference(t *testing.T) {
	files := map[string]string{
		"package.json": `{"name":"p","exports":"./entry.js"}`,
		"app.mjs":      "import 'p'\n",
		"entry.js":     "",
	}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{"p": "entry.js"})
}

func TestJSReviewExtendsOptions(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"extends":["./a.json","./b.json"],"compilerOptions":{"module":"preserve"}}`,
		"a.json":        `{"compilerOptions":{"paths":{"alias":["./lib.ts"]}}}`,
		"b.json":        `{"compilerOptions":{"strict":true}}`,
		"app.ts":        "import 'alias'\n",
		"lib.ts":        "",
	}
	wantTargets(t, jsTargets(t, files, "app.ts"), map[string]string{"alias": "lib.ts"})
}

func TestJSReviewConfigOwnership(t *testing.T) {
	files := map[string]string{
		"tsconfig.json":     `{"files":["app/main.ts"],"compilerOptions":{"module":"preserve","paths":{"alias":["./lib.ts"]}}}`,
		"app/tsconfig.json": `{"files":["other.ts"],"compilerOptions":{"module":"preserve","paths":{"alias":["./decoy.ts"]}}}`,
		"app/main.ts":       "import 'alias'\n",
		"app/other.ts":      "",
		"lib.ts":            "",
		"app/decoy.ts":      "",
	}
	wantTargets(t, jsTargets(t, files, "app/main.ts"), map[string]string{"alias": "lib.ts"})
}

func TestJSReviewWorkspaceBuildGuess(t *testing.T) {
	files := map[string]string{
		"package.json":             `{"workspaces":["packages/*"]}`,
		"packages/p/package.json":  `{"name":"p","main":"dist/widget.js"}`,
		"packages/p/src/widget.js": "",
		"app.cjs":                  "require('p')\n",
	}
	wantTargets(t, jsTargets(t, files, "app.cjs"), map[string]string{"p": "?workspace_entry_unbuilt"})
	files["packages/p/tsconfig.json"] = `{"compilerOptions":{"allowJs":true,"rootDir":"src","outDir":"dist"}}`
	wantTargets(t, jsTargets(t, files, "app.cjs"), map[string]string{"p": "packages/p/src/widget.js"})
}

func TestJSReviewPnpmSemverLink(t *testing.T) {
	files := map[string]string{
		"pnpm-workspace.yaml":     "packages:\n  - app\n  - packages/*\nlinkWorkspacePackages: true\n",
		"app/package.json":        `{"dependencies":{"p":"^1.0.0"}}`,
		"packages/p/package.json": `{"name":"p","version":"1.1.0","main":"index.js"}`,
		"packages/p/index.js":     "",
		"app/main.ts":             "import 'p'\n",
	}
	wantTargets(t, jsTargets(t, files, "app/main.ts"), map[string]string{"p": "packages/p/index.js"})
	files["app/package.json"] = `{"dependencies":{"p":"^2.0.0"}}`
	wantTargets(t, jsTargets(t, files, "app/main.ts"), map[string]string{"p": "?workspace_link_unverified"})
	files["app/package.json"] = `{"dependencies":{"alias":"workspace:p@^1.0.0"}}`
	files["app/main.ts"] = "import 'alias'\n"
	wantTargets(t, jsTargets(t, files, "app/main.ts"), map[string]string{"alias": "packages/p/index.js"})
}

func TestJSReviewPnpmLockDocuments(t *testing.T) {
	files := map[string]string{
		"pnpm-workspace.yaml":     "packages: [app, packages/*]\n",
		"package.json":            `{"dependencies":{"p":"workspace:*"}}`,
		"main.ts":                 "import 'p'\n",
		"app/package.json":        `{"dependencies":{"p":"workspace:*","q":"workspace:*"}}`,
		"app/main.ts":             "import 'p'\nimport 'q'\n",
		"packages/p/package.json": `{"name":"p","main":"index.js"}`,
		"packages/p/index.js":     "",
		"packages/q/package.json": `{"name":"q","main":"index.js"}`,
		"packages/q/index.js":     "",
	}
	const boot = `---
lockfileVersion: '9.0'
importers:
  .:
    configDependencies: {}
    packageManagerDependencies:
      pnpm: {specifier: 12.25.1, version: 12.25.1}
`
	const project = `---
lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      p: {specifier: 'workspace:*', version: 'link:packages/p'}
  app:
    dependencies:
      p: {specifier: 'workspace:*', version: 'link:../packages/p'}
      q: {specifier: 'workspace:*', version: 'link:../packages/q'}
`
	known := map[string]string{"p": "packages/p/index.js", "q": "packages/q/index.js"}
	unknown := map[string]string{"p": "?workspace_link_unverified", "q": "?workspace_link_unverified"}
	t.Run("boot and project", func(t *testing.T) {
		files["pnpm-lock.yaml"] = boot + project
		wantTargets(t, jsTargets(t, files, "main.ts"), map[string]string{"p": "packages/p/index.js"})
		wantTargets(t, jsTargets(t, files, "app/main.ts"), known)
	})
	t.Run("identical importers", func(t *testing.T) {
		files["pnpm-lock.yaml"] = project + project
		wantTargets(t, jsTargets(t, files, "app/main.ts"), known)
	})
	t.Run("conflicting importers", func(t *testing.T) {
		files["pnpm-lock.yaml"] = project + `---
lockfileVersion: '9.0'
importers:
  app:
    dependencies:
      p: {specifier: 'workspace:*', version: 'link:../packages/q'}
      q: {specifier: 'workspace:*', version: 'link:../packages/q'}
`
		wantTargets(t, jsTargets(t, files, "app/main.ts"), unknown)
		wantTargets(t, jsTargets(t, files, "main.ts"), map[string]string{"p": "packages/p/index.js"})
	})
	t.Run("malformed later document", func(t *testing.T) {
		files["pnpm-lock.yaml"] = project + "---\nimporters: [\n"
		wantTargets(t, jsTargets(t, files, "app/main.ts"), unknown)
	})
}

func TestJSReviewTernaryImport(t *testing.T) {
	files := map[string]string{"app.mjs": "export const load = (flag, name) => flag ? import(name) : null\n"}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{"name": "?dynamic_import"})
}

func TestJSReviewNestedCallCost(t *testing.T) {
	for _, size := range []int{128 << 10, 512 << 10} {
		n := (size - len("'./lib.js'")) / len("require( )")
		source := strings.Repeat("require( ", n) + "'./lib.js'" + strings.Repeat(")", n)
		snap, err := NewSnapshot(memoryTree(map[string]string{"app.cjs": source, "lib.js": ""}))
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		facts := snap.ExtractFile("app.cjs", source, ExtractOptions{})
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		allocated := after.TotalAlloc - before.TotalAlloc
		t.Logf("%d bytes: %v, %d allocated bytes", len(source), elapsed, allocated)
		if len(facts.Imports) != n {
			t.Fatalf("got %d sites, want %d", len(facts.Imports), n)
		}
		if elapsed > time.Second || allocated > uint64(len(source))*256 {
			t.Fatalf("nested calls exceeded the time or linear allocation bound")
		}
	}
}

func TestJSReviewCommonJSMain(t *testing.T) {
	files := map[string]string{
		"package.json": `{"main":"./entry.cjs"}`,
		"app.cjs":      "require('.')\n",
		"index.js":     "",
		"entry.cjs":    "",
	}
	wantTargets(t, jsTargets(t, files, "app.cjs"), map[string]string{".": "entry.cjs"})
}

func TestJSReviewLocalImportsRemap(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"module":"nodenext","rootDir":"./src","outDir":"./dist"}}`,
		"package.json":  `{"imports":{"#lib":"./dist/lib.mjs"}}`,
		"src/app.mts":   "import '#lib'\n",
		"src/lib.mts":   "",
	}
	wantTargets(t, jsTargets(t, files, "src/app.mts"), map[string]string{"#lib": "src/lib.mts"})
}

func TestJSReviewComputedRequireResolve(t *testing.T) {
	files := map[string]string{"app.cjs": "require.resolve(process.env.TARGET)\n"}
	wantTargets(t, jsTargets(t, files, "app.cjs"), map[string]string{"process.env.TARGET": "?dynamic_import"})
	files["app.cjs"] += "require.resolve('./lib.cjs', { paths: [base] })\n"
	files["lib.cjs"] = ""
	wantTargets(t, jsTargets(t, files, "app.cjs"), map[string]string{"./lib.cjs": "?js_require_resolve_paths_unverified"})
}

func TestJSReviewContinuedImport(t *testing.T) {
	files := map[string]string{"app.mjs": "import('./li\\\nb.js')\n", "lib.js": ""}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{"./lib.js": "lib.js"})
}

func TestJSReviewCompactReexport(t *testing.T) {
	files := map[string]string{"app.mjs": "export{a}from './lib.mjs'\n", "lib.mjs": "export const a = 1\n"}
	wantTargets(t, jsTargets(t, files, "app.mjs"), map[string]string{"./lib.mjs": "lib.mjs"})
}

func TestJSReviewJSXText(t *testing.T) {
	files := map[string]string{"app.tsx": "export const V = () => <span>import(`./lib.js`)</span>\n", "lib.js": ""}
	if got := jsTargets(t, files, "app.tsx"); len(got) != 0 {
		t.Fatalf("JSX text produced import sites: %v", got)
	}
	files["app.tsx"] = "const generic = value as (<T>(x: T) => T);\n" +
		"export const V = () => <>don't import('./decoy.js')< br />" +
		`<Widget /* comment: {require('./decoy.js')} */ title="don't require('./decoy.js')" action={() => import('./lib.js')} />` +
		"{<span>{import('./other.js')}</span>}</ >;\nexport{a}from './after.js'\n"
	files["other.js"], files["after.js"], files["decoy.js"] = "", "", ""
	got := jsTargets(t, files, "app.tsx")
	wantTargets(t, got, map[string]string{"./lib.js": "lib.js", "./other.js": "other.js", "./after.js": "after.js"})
	if len(got) != 3 {
		t.Fatalf("JSX expressions and following code produced unexpected sites: %v", got)
	}
}

func TestJSReviewUnreadManifest(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"module":"nodenext"}}`,
		"package.json":  strings.Repeat(" ", 512<<10) + `{"imports":{"#lib":"./lib.mts"}}`,
		"app.mts":       "import '#lib'\n",
		"lib.mts":       "",
	}
	tree := memoryTree(files, "package.json") // Metadata exceeding the commit reader's limit is omitted.
	snap, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.ExtractFile("app.mts", files["app.mts"], ExtractOptions{}).Imports
	if len(got) != 1 || got[0].Line != 1 || got[0].Unknown != "package_metadata_unavailable" {
		t.Fatalf("got %+v, want an unavailable package metadata unknown at line 1", got)
	}
}

func TestJSReviewSymlinkLoop(t *testing.T) {
	files := map[string]string{"app.mjs": "import './lib.mjs'\n", "lib.mjs": "loop.mjs", "loop.mjs": "lib.mjs"}
	tree := memoryTree(files)
	tree.Entries = []TreeEntry{{Path: "app.mjs"}, {Path: "lib.mjs", Mode: modeSymlink}, {Path: "loop.mjs", Mode: modeSymlink}}
	snap, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.ExtractFile("app.mjs", files["app.mjs"], ExtractOptions{}).Imports
	if len(got) != 1 || got[0].Line != 1 || got[0].Unknown != ReasonMissingTarget || got[0].Target != "" {
		t.Fatalf("got %+v, want an unknown at line 1", got)
	}
}

func TestJSReviewJSONCString(t *testing.T) {
	files := map[string]string{
		"tsconfig.json": `{"compilerOptions":{"paths":{"alias":["./lib,}.ts"]}}}`,
		"app.ts":        "import 'alias'\n",
		"lib,}.ts":      "",
		"lib}.ts":       "",
	}
	wantTargets(t, jsTargets(t, files, "app.ts"), map[string]string{"alias": "lib,}.ts"})
}
