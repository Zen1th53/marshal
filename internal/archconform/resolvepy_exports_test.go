package archconform

import "testing"

func TestPythonInitializerBinding(t *testing.T) {
	for name, init := range map[string]string{
		"assignment": "__version__ = '1'",
		"function":   "def __version__(): pass",
		"class":      "class __version__: pass",
		"import":     "from .__version__ import __version__",
	} {
		t.Run(name, func(t *testing.T) {
			assertPythonSites(t, map[string]string{
				"src/requests/__init__.py":    init,
				"src/requests/__version__.py": "__version__ = '1'",
				"src/requests/help.py":        "from . import __version__ as requests_version",
			}, "src/requests/help.py", ".=src/requests/__init__.py")
		})
	}
}

func TestPythonInitializerChildImports(t *testing.T) {
	files := map[string]string{
		"django/__init__.py":             "",
		"django/conf/__init__.py":        "from django.conf import global_settings",
		"django/conf/global_settings.py": "",
		"django/models/__init__.py":      "from .fields import *\nfrom .signals import Signal",
		"django/models/fields.py":        "pattern = r\"[\\\"\\x00-\\x1F]\"\ndef field(): pass\n__all__ = ['field']",
		"django/models/signals.py":       "class Signal: pass",
		"django/models/query.py":         "from django.models import signals",
	}
	assertPythonSites(t, files, "django/conf/__init__.py", "django.conf.global_settings=django/conf/global_settings.py")
	assertPythonSites(t, files, "django/models/query.py", "django.models.signals=django/models/signals.py")
	files["django/models/fields.py"] = "from external import *"
	assertPythonSites(t, files, "django/models/query.py", "django.models.signals=?py_package_attribute")
}

func TestPythonRebindingLoadedChild(t *testing.T) {
	assertPythonSites(t, map[string]string{
		"src/poetry/layouts/__init__.py": "from .layout import Layout\ndef layout(name): return Layout",
		"src/poetry/layouts/layout.py":   "class Layout: pass",
		"tests/conftest.py":              "from poetry.layouts import layout",
	}, "tests/conftest.py", "poetry.layouts=src/poetry/layouts/__init__.py")
}
