package archconform

import "testing"

func TestJSInferredProjectUsesNearestConfig(t *testing.T) {
	const runner = "extensions/copilot/.vscode/extensions/visualization-runner/extension.ts"
	const fixture = "extensions/copilot/src/extension/prompts/node/test/fixtures/pullRequestModel.ts"
	const shim = "extensions/copilot/src/util/common/test/shims/vscodeTypesShim.ts"
	const colorize = "extensions/vscode-colorize-tests/test/colorize-fixtures/test.js"
	files := map[string]string{
		"extensions/copilot/tsconfig.json": `{"compilerOptions":{"moduleResolution":"bundler","paths":{"vscode":["./src/util/common/test/shims/vscodeTypesShim.ts"]}},"include":["src"],"exclude":["src/extension/prompts/node/test/fixtures/**/*"]}`,
		runner:                             "import { Range } from 'vscode'\n",
		fixture:                            "import type { Uri } from 'vscode'\n",
		shim:                               "",
		"extensions/vscode-colorize-tests/tsconfig.json": `{"compilerOptions":{"module":"commonjs"},"include":["src/**/*"]}`,
		colorize:                 "var tsb = require('../../../../build/lib/tsb');\n",
		"build/lib/tsb/index.ts": "",
	}
	wantTargets(t, jsTargets(t, files, runner), map[string]string{"vscode": shim})
	wantTargets(t, jsTargets(t, files, fixture), map[string]string{"vscode": shim})
	wantTargets(t, jsTargets(t, files, colorize), map[string]string{"../../../../build/lib/tsb": "build/lib/tsb/index.ts"})
}

func TestJSImportTypeUsesFileFormat(t *testing.T) {
	const importer = "client/src/test/schemaRequestTestUtils.ts"
	files := map[string]string{
		"package.json":                      `{"type":"module"}`,
		"client/package.json":               `{"name":"json-language-features"}`,
		"client/tsconfig.json":              `{"compilerOptions":{"module":"node16"}}`,
		importer:                            "type UrlMatcher = typeof import('../utils/urlMatch');\ntype ClientMain = import('../node/jsonClientMain').ClientMain;\nconst running = typeof import('../runtime');\n",
		"client/src/utils/urlMatch.ts":      "",
		"client/src/node/jsonClientMain.ts": "",
		"client/src/runtime.ts":             "",
	}
	wantTargets(t, jsTargets(t, files, importer), map[string]string{
		"../utils/urlMatch": "client/src/utils/urlMatch.ts", "../node/jsonClientMain": "client/src/node/jsonClientMain.ts", "../runtime": "?missing_target",
	})
}

func TestJSClassicProjectWorkspaceEntry(t *testing.T) {
	const sample = "sample/09-babel-example/src/app.module.js"
	files := map[string]string{
		"package.json":                          `{"workspaces":["packages/*"]}`,
		"sample/09-babel-example/jsconfig.json": `{"compilerOptions":{"target":"ES6"}}`,
		sample:                                  "import { Module } from '@nestjs/common';\n",
		"packages/common/package.json":          `{"name":"@nestjs/common","type":"module","main":"./index.js","exports":{".":"./index.js"}}`,
		"packages/common/index.ts":              "",
	}
	wantTargets(t, jsTargets(t, files, sample), map[string]string{"@nestjs/common": "packages/common/index.ts"})
}
