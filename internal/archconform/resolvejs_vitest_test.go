package archconform

import "testing"

func TestJSVitestRelativeResolution(t *testing.T) {
	const spec = "packages/common/test/decorators/optional.decorator.spec.ts"
	const directorySpec = "packages/microservices/test/context/rpc-context-creator.spec.ts"
	const ordinary = "packages/common/test/decorators/ordinary.ts"
	const excluded = "packages/common/test/decorators/fixtures/nested/excluded.spec.ts"
	const sample = "sample/11-swagger/src/cats/cats.controller.spec.ts"
	files := map[string]string{
		"package.json":                        `{"type":"module"}`,
		"tsconfig.json":                       `{"compilerOptions":{"module":"node16","moduleResolution":"node16"}}`,
		"vitest.config.mts":                   "import { defineConfig } from 'vitest/config';\nexport default defineConfig({ test: { root: './', include: ['packages/**/*.spec.ts'], exclude: ['**/fixtures/**'] } });\n",
		spec:                                  "import { OPTIONAL_DEPS_METADATA } from '../../constants';\nimport { Optional } from '../../index';\n",
		directorySpec:                         "import { Logger } from '../../../common';\n",
		ordinary:                              "import { OPTIONAL_DEPS_METADATA } from '../../constants';\n",
		excluded:                              "import { OPTIONAL_DEPS_METADATA } from '../../../../constants';\n",
		"packages/common/constants.ts":        "",
		"packages/common/index.ts":            "",
		"sample/11-swagger/vitest.config.mts": "import { defineConfig } from 'vitest/config';\nexport default defineConfig({ test: { root: './', include: ['src/**/*.spec.ts'] } });\n",
		sample:                                "import { CreateCatDto } from './dto/create-cat.dto';\n",
		"sample/11-swagger/src/cats/dto/create-cat.dto.ts": "",
	}
	wantTargets(t, jsTargets(t, files, spec), map[string]string{"../../constants": "packages/common/constants.ts", "../../index": "packages/common/index.ts"})
	wantTargets(t, jsTargets(t, files, directorySpec), map[string]string{"../../../common": "packages/common/index.ts"})
	wantTargets(t, jsTargets(t, files, ordinary), map[string]string{"../../constants": "?missing_target"})
	wantTargets(t, jsTargets(t, files, excluded), map[string]string{"../../../../constants": "?missing_target"})
	wantTargets(t, jsTargets(t, files, sample), map[string]string{"./dto/create-cat.dto": "sample/11-swagger/src/cats/dto/create-cat.dto.ts"})
	files["vitest.config.mts"] = "import { defineConfig } from 'vitest/config';\nexport default defineConfig({ test: { include: patterns } });\n"
	wantTargets(t, jsTargets(t, files, spec), map[string]string{"../../constants": "?missing_target"})
}
