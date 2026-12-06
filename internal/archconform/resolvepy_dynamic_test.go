package archconform

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPythonRelativeImportCall(t *testing.T) {
	files := map[string]string{"sub.py": "", "pkg/__init__.py": "", "pkg/sub.py": "", "pkg/a.py": "__import__('sub', globals(), locals(), [], 1)\n__import__(name='sub', globals=env, level=1)"}
	assertPythonSites(t, files, "pkg/a.py", "sub=?dynamic_import sub=pkg/sub.py")
}

func TestPythonImportCallIdentity(t *testing.T) {
	files := map[string]string{"foo.py": "", "app.py": "class Loader:\n    def import_module(self, path): pass\n    def run(self): self.import_module('foo')\nclass import_module(object):\n    pass\n"}
	assertPythonSites(t, files, "app.py", "")

	files["app.py"] = "from importlib import import_module as load\ndef run(load):\n    return load('foo')\n"
	assertPythonSites(t, files, "app.py", "foo=?dynamic_import importlib=ext")

	files["app.py"] = "from importlib import import_module\ndef \\\n import_module(path): pass\nclass import_module(object): pass\n"
	assertPythonSites(t, files, "app.py", "importlib=ext")
}

func TestPythonContinuedImportCall(t *testing.T) {
	files := map[string]string{"pkg/a.py": "", "app.py": "import importlib\nimportlib.import_module \\\n    ('pkg.a')\n__import__ \\\r\n    ('pkg.a')"}
	assertPythonSites(t, files, "app.py", "importlib=ext pkg.a=pkg/a.py pkg.a=pkg/a.py")
}

func TestPythonImportCallFromlist(t *testing.T) {
	files := map[string]string{"pkg/__init__.py": "", "pkg/sub.py": "", "app.py": "__import__('pkg', globals(), locals(), ['sub'])\n__import__('pkg', fromlist=('sub',))\n__import__('pkg', fromlist=names)"}
	assertPythonSites(t, files, "app.py", "pkg.sub=pkg/sub.py pkg.sub=pkg/sub.py pkg=?dynamic_import")
}

func TestPythonImportCallKeywordAndComment(t *testing.T) {
	files := map[string]string{"app/__init__.py": "", "app/plugins/__init__.py": "", "app/plugins/one.py": "", "app/run.py": "import importlib\nimportlib.import_module(name='app.plugins.one')\nimportlib.import_module('.one', package='app.plugins')\nimportlib.import_module(\n    'app.plugins.one' # load plugin\n)"}
	assertPythonSites(t, files, "app/run.py", "app.plugins.one=app/plugins/one.py app.plugins.one=app/plugins/one.py app.plugins.one=app/plugins/one.py importlib=ext")
}

func TestPythonImportCallAlias(t *testing.T) {
	files := map[string]string{"pkg/a.py": "", "app.py": "from importlib import import_module as load\nload('pkg.a')\nimport importlib as machinery\nmachinery.import_module('pkg.a')"}
	assertPythonSites(t, files, "app.py", "importlib=ext importlib=ext pkg.a=pkg/a.py pkg.a=pkg/a.py")
}

func TestPythonImportExcerptUTF8(t *testing.T) {
	files := map[string]string{"app.py": "import importlib\nimportlib.import_module(\"" + strings.Repeat("é", 35) + "\" + x)"}
	got := pySites(t, files, "app.py")
	if !utf8.ValidString(got) || !strings.Contains(got, "…") && !strings.Contains(got, "...") {
		t.Fatalf("excerpt = %q", got)
	}
}
