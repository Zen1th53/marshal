package archconform

import "testing"

func TestPythonSharedEnvironment(t *testing.T) {
	for name, config := range map[string]string{
		"uv":              "[tool.uv.workspace]\nmembers = ['packages/**']\nexclude = ['packages/fixture']",
		"pdm":             "[tool.pdm.workspace]\nmembers = ['packages/pytest-homeassistant', 'packages/hassfest']",
		"hatch":           "[tool.hatch.envs.default]\nworkspace.members = ['packages/pytest-homeassistant', 'packages/hassfest']",
		"hatch features":  "[tool.hatch.envs.default]\nworkspace.members = [{path = 'packages/pytest-homeassistant', features = ['test']}, 'packages/hassfest']",
		"hatch named env": "[tool.hatch.envs.test]\nworkspace.members = ['packages/pytest-homeassistant', 'packages/hassfest']",
		"pytest":          "[tool.pytest.ini_options]\npythonpath = ['.', 'packages/pytest-homeassistant', 'packages/hassfest']",
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"pyproject.toml":                                               config,
				"homeassistant/__init__.py":                                    "",
				"packages/pytest-homeassistant/pyproject.toml":                 "[project]\nname = 'pytest-homeassistant'",
				"packages/pytest-homeassistant/pytest_homeassistant/common.py": "import homeassistant\nfrom hassfest import model",
				"packages/hassfest/pyproject.toml":                             "[project]\nname = 'hassfest'",
				"packages/hassfest/hassfest/model.py":                          "",
				"packages/fixture/pyproject.toml":                              "[project]\nname = 'fixture'",
				"packages/fixture/fixture.py":                                  "",
				"services/other/pyproject.toml":                                "",
				"services/other/main.py":                                       "import pytest_homeassistant.common",
				"tests/components/test_switch.py":                              "from pytest_homeassistant.common import MockConfigEntry\nimport fixture",
			}
			assertPythonSites(t, files, "tests/components/test_switch.py", "fixture=?py_import_path pytest_homeassistant.common=packages/pytest-homeassistant/pytest_homeassistant/common.py")
			assertPythonSites(t, files, "packages/pytest-homeassistant/pytest_homeassistant/common.py", "hassfest.model=packages/hassfest/hassfest/model.py homeassistant=homeassistant/__init__.py")
			assertPythonSites(t, files, "services/other/main.py", "pytest_homeassistant.common=?py_import_path")
		})
	}
}

func TestPythonLocalDependency(t *testing.T) {
	for name, config := range map[string]string{
		"poetry": "[tool.poetry.dependencies]\nhassfest = {path = '../hassfest', develop = true}",
		"pdm":    "[project]\ndependencies = ['hassfest @ file:///${PROJECT_ROOT}/../hassfest']",
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"packages/core/pyproject.toml":                      config,
				"packages/core/tests/test_brand_images.py":          "from hassfest import brand_images",
				"packages/hassfest/pyproject.toml":                  "[tool.hatch.build.targets.wheel]\npackages = ['python/hassfest']",
				"packages/hassfest/python/hassfest/brand_images.py": "",
				"tools/pyproject.toml":                              "",
				"tools/main.py":                                     "from hassfest import brand_images",
			}
			assertPythonSites(t, files, "packages/core/tests/test_brand_images.py", "hassfest.brand_images=packages/hassfest/python/hassfest/brand_images.py")
			assertPythonSites(t, files, "tools/main.py", "hassfest=?py_import_path")
		})
	}
}

func TestPythonPytestRoot(t *testing.T) {
	for file, config := range map[string]string{
		"pytest.ini":     "[pytest]\npythonpath =\n    support\n    'fixture paths'",
		"setup.cfg":      "[tool:pytest]\npythonpath = support 'fixture paths'",
		"pyproject.toml": "[tool.pytest.ini_options]\npythonpath = 'support \"fixture paths\"'",
	} {
		t.Run(file, func(t *testing.T) {
			files := map[string]string{
				"project/" + file:                                      "",
				"project/tests/integration/conftest.py":                "",
				"project/tests/integration/cases/__init__.py":          "",
				"project/tests/integration/cases/test_brand_images.py": "import fixtures\nimport configured\nimport spaced",
				"project/tests/integration/fixtures.py":                "",
				"project/support/configured.py":                        "",
				"project/fixture paths/spaced.py":                      "",
				"app.py":                                               "import fixtures\nimport configured",
			}
			files["project/"+file] = config
			assertPythonSites(t, files, "project/tests/integration/cases/test_brand_images.py", "configured=project/support/configured.py fixtures=project/tests/integration/fixtures.py spaced=project/fixture paths/spaced.py")
			assertPythonSites(t, files, "app.py", "configured=?py_import_path fixtures=?py_import_path")
		})
	}
}

func TestPythonLiteralSearchPath(t *testing.T) {
	files := map[string]string{
		"docs/conf.py":                "import sys\nfrom os.path import abspath, dirname, join\nsys.path.append(abspath(join(dirname(__file__), '_ext')))\nimport github_links\nextensions = ['djangodocs']",
		"docs/_ext/djangodocs.py":     "from github_links import get_branch",
		"docs/_ext/github_links.py":   "def get_branch(): pass",
		"tools/manage.py":             "import sys as system\nfrom pathlib import Path\nimport supporting\nsystem.path.insert(0, str(Path(__file__).resolve().parent / 'support'))\nimport supporting",
		"tools/support/supporting.py": "",
		"app.py":                      "import github_links\nimport supporting",
	}
	assertPythonSites(t, files, "docs/conf.py", "github_links=docs/_ext/github_links.py os.path=ext sys=ext")
	assertPythonSites(t, files, "docs/_ext/djangodocs.py", "github_links=docs/_ext/github_links.py")
	assertPythonSites(t, files, "tools/manage.py", "pathlib=ext supporting=ext supporting=tools/support/supporting.py sys=ext")
	assertPythonSites(t, files, "app.py", "github_links=?py_import_path supporting=ext")
}

func TestPythonPytestCollectionScope(t *testing.T) {
	files := map[string]string{
		"pyproject.toml":                              "[tool.pytest.ini_options]\ntestpaths = ['tests']\naddopts = '--import-mode=importlib'",
		"script/hassfest/checks/__init__.py":          "",
		"script/hassfest/checks/test_before_setup.py": "",
		"script/hassfest/zeroconf.py":                 "",
		"tests/integration/conftest.py":               "",
		"tests/integration/test_discovery.py":         "import helpers",
		"tests/integration/helpers.py":                "",
		"homeassistant/__init__.py":                   "",
		"homeassistant/discovery.py":                  "import zeroconf",
	}
	assertPythonSites(t, files, "homeassistant/discovery.py", "zeroconf=ext")
	assertPythonSites(t, files, "tests/integration/test_discovery.py", "helpers=?py_import_path")
}
