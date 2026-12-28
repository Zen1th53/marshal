package links

import (
	"context"
	"os"
	"strings"
	"testing"
)

func snippet(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestModuleDeclarations(t *testing.T) {
	check(t, map[string]string{
		"tests/custom/shared.ts": snippet(t, "server.ts"),
		"src/server/index.js":    "",
		"src/server/index.d.ts":  snippet(t, "server.d.ts"),
		"src/server/public.d.ts": "",
	}, []string{"tests/custom/shared.ts:1 render > src/server/index.d.ts", "src/server/index.d.ts:1 Csp > src/server/public.d.ts"}, nil)
}

func TestModuleExplicitExtension(t *testing.T) {
	check(t, map[string]string{
		"docs.ts":              snippet(t, "docs.ts"),
		"typedoc-markdown.mjs": "",
	}, nil, []string{"docs.ts:1"})
}

func TestModuleConditions(t *testing.T) {
	check(t, map[string]string{
		"package.json": `{"name":"svelte","exports":{"./internal/init-operations":{"browser":"./browser.js","require":"./legacy.js","default":"./server.js"}}}`,
		"client.js":    snippet(t, "client.js"),
		"app.cjs":      "require('svelte/internal/init-operations')",
		"browser.js":   "", "server.js": "", "legacy.js": "",
	}, []string{"client.js:1 init-operations > server.js", "app.cjs:1 init-operations > legacy.js"}, nil)
}

func TestModuleWorkspaceScope(t *testing.T) {
	check(t, map[string]string{
		"tsconfig.json":             `{"compilerOptions":{"paths":{"vue":["./packages/vue/src"]}}}`,
		"debug/tsconfig.json":       `{"compilerOptions":{"moduleResolution":"bundler"}}`,
		"debug/main.ts":             snippet(t, "debug.ts"),
		"proxy.ts":                  snippet(t, "proxy.ts"),
		"packages/vue/package.json": `{"name":"vue","exports":{".":{"import":{"node":"./index.mjs","default":"./dist/vue.js"}},"./dist/*":"./dist/*"}}`,
		"packages/vue/index.mjs":    "",
		"packages/vue/src/index.ts": "",
	}, nil, []string{"debug/main.ts:1", "proxy.ts:1"})
}

func TestModuleConfigDiscovery(t *testing.T) {
	check(t, map[string]string{
		"tsconfig.json":             `{"compilerOptions":{"paths":{"vue":["./packages/vue/src"]}}}`,
		"tests/tsconfig.test.json":  `{"compilerOptions":{"moduleResolution":"bundler"}}`,
		"tests/main.ts":             snippet(t, "debug.ts"),
		"packages/vue/src/index.ts": "",
	}, []string{"tests/main.ts:1 createApp > packages/vue/src/index.ts"}, nil)
}

func TestModuleMissingBase(t *testing.T) {
	check(t, map[string]string{
		"tsconfig.json":     `{"extends":"./.nuxt/tsconfig.json"}`,
		"pages/store.vue":   snippet(t, "store.vue"),
		"shared-promise.ts": "",
	}, nil, []string{"pages/store.vue:2"})
}

func TestModuleExternalDependency(t *testing.T) {
	check(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"paths":{"@vue/*":["./packages/*/src"]}}}`,
		"package.json":  `{"dependencies":{"@vue/consolidate":"^1.0.0"}}`,
		"compile.ts":    snippet(t, "compile.ts"),
	}, nil, nil)
}

func moduleWarning(t *testing.T, file, reason string) {
	t.Helper()
	src := snippet(t, file)
	uses, problems, err := Read(t.Context(), []string{file}, func(_ context.Context, paths []string, visit func(string, []byte, string)) error {
		for _, p := range paths {
			visit(p, []byte(src), "")
		}
		return nil
	})
	if err != nil || len(uses) != 0 || len(problems) != 1 || problems[0].Line != 1 || !strings.Contains(problems[0].Text, reason) {
		t.Errorf("%s: %v %v %v", file, uses, problems, err)
	}
}

func TestModuleComputed(t *testing.T) {
	moduleWarning(t, "view.js", "cannot be resolved without running the program")
}

func TestModuleUnavailable(t *testing.T) {
	moduleWarning(t, "dist.js", "no matching project file")
	moduleWarning(t, "template.js", "no matching project file")
	moduleWarning(t, "alias.svelte", "no matching project file")
}

func TestModuleLocalConstant(t *testing.T) {
	check(t, map[string]string{
		"hmr.js":                             snippet(t, "hmr.js"),
		"_output/client/Child.svelte.js":     "",
		"_output/client/Component.svelte.js": "",
	}, []string{"hmr.js:2 Component.svelte.js > _output/client/Component.svelte.js", "hmr.js:4 Child.svelte.js > _output/client/Child.svelte.js"}, nil)
}
