package archconform

import "path"

// Reserve the Python resolver's metadata, test roots, Sphinx roots and
// package initializers even in builds without Python project indexing.
// Snapshot also tracks indirect reads, such as exports from another module.
func isPythonResolutionInput(file string) bool {
	switch path.Base(file) {
	case "pyproject.toml", "setup.cfg", "setup.py", "hatch.toml",
		"pytest.ini", ".pytest.ini", "tox.ini", "conftest.py", "conf.py", "__init__.py":
		return true
	}
	return false
}
