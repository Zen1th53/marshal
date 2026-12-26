package links

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
)

// check reads files and compares "from:line name > to" and the problems' places.
func check(t *testing.T, project map[string]string, want, unclear []string) {
	t.Helper()
	var paths []string
	for p := range project {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	uses, problems, err := Read(t.Context(), paths, func(_ context.Context, list []string, visit func(string, []byte, string)) error {
		for _, p := range list {
			visit(p, []byte(project[p]), "")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got, wrong []string
	for _, u := range uses {
		got = append(got, fmt.Sprintf("%s:%d %s > %s", u.From, u.Line, u.Name, strings.Join(u.To, "|")))
	}
	for _, p := range problems {
		wrong = append(wrong, fmt.Sprintf("%s:%d", p.File, p.Line))
		t.Log(p.Text)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("uses:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(wrong, unclear) {
		t.Errorf("problems %q, want %q", wrong, unclear)
	}
}

func TestScript(t *testing.T) {
	check(t, map[string]string{
		"package.json":                `{"name":"shop","workspaces":["packages/*"],"imports":{"#db":{"node":"./src/db.ts"}}}`,
		"tsconfig.json":               "{ // comment\n\"extends\":\"./config/base\", \"compilerOptions\":{\"strict\":true,},}",
		"config/base.json":            `{"compilerOptions":{"baseUrl":"..","paths":{"@app/*":["src/*"],"*":["types/*"]}}}`,
		"src/db.ts":                   "export const db = 1\n",
		"src/style.css":               "a{}",
		"src/page/index.tsx":          "export const Page = () => <p>Don't import x from './nothing' // {1/2}</p>;\nconst less = (a, b) => a.x! < b.y! ? 1 : 2;\nconst In = <input // don't { stop\n  a=\"1\" />;\nimport type { A } from '../a';\n",
		"src/a.ts":                    "// import x from './gone'\nconst s = \"import y from './gone'\"\nimport React, {\n  useState } from 'react'\nimport { Page as P } from './page'\nimport { db } from '#db'\nimport './style.css'\nexport * from '@app/b.js'\nconst later = () => import('./c.vue')\n",
		"src/b.ts":                    "import { price } from '@shop/price'\nimport { tax } from '@shop/price/tax'\nimport '@shop/built'\nimport { x } from 'src/db'\n",
		"src/c.vue":                   "<template>import q from './gone'</template>\n<script setup lang=\"ts\">\nimport { db } from '@/db'\n</script>\n<script src=\"./a.ts\"></script>\n",
		"src/d.js":                    "const a = require('./a')\nconst p = require('path')\nrequire(name)\nimport z from './gone'\n",
		"src/e.ts":                    "import x from '@app/gone'\nimport pic from './gone.svg'\n",
		"packages/price/package.json": `{"name":"@shop/price","exports":{".":{"import":"./dist/index.js"},"./*":"./src/*.ts"}}`,
		"packages/price/src/index.ts": "export const price = 1\n",
		"packages/price/src/tax.ts":   "export const tax = 1\n",
		"packages/built/package.json": `{"name":"@shop/built","main":"dist/main.js"}`,
		"packages/path/package.json":  `{"name":"path"}`,
	}, []string{
		"src/page/index.tsx:5 A > src/a.ts",
		"src/a.ts:5 Page > src/page/index.tsx",
		"src/a.ts:6 db > src/db.ts",
		"src/a.ts:8 b.js > src/b.ts",
		"src/a.ts:9 c.vue > src/c.vue",
		"src/b.ts:1 price > packages/price/src/index.ts",
		"src/b.ts:2 tax > packages/price/src/tax.ts",
		"src/b.ts:3 built > packages/built/package.json",
		"src/b.ts:4 x > src/db.ts",
		"src/c.vue:3 db > src/db.ts",
		"src/c.vue:5 a.ts > src/a.ts",
		"src/d.js:1 a > src/a.ts",
	}, []string{"src/d.js:3", "src/e.ts:1"})
}

func TestPython(t *testing.T) {
	check(t, map[string]string{
		"pyproject.toml":       "",
		"src/shop/__init__.py": "from .price import total as t\n",
		"src/shop/price.py":    "'''\nimport gone\n'''\nimport os, shop.store as store\nfrom . import (\n  tax,  # import gone\n  total,\n)\nif os: from .store import load\n",
		"src/shop/tax.py":      "import json; import requests\nx = 'import gone'\ndef f():\n    from ..gone import y\n",
		"src/shop/store.py":    "from importlib import import_module\nimport_module('shop.tax')\nimport_module(name)\nyield_from = 1\n",
		"src/shop/json.py":     "",
		"src/shop/deep/a.py":   "from ..price import \\\n  total\nfrom shop.gone import z\n",
		"tests/test_shop.py":   "from shop import tax, price\nimport helper\nfrom docker import client\n",
		"tests/helper.py":      "",
		"docker/build.py":      "import types\n",
		"tools/one/make.py":    "import types\nfrom shop.price import total\n",
		"tools/one/types.py":   "",
	}, []string{
		"src/shop/__init__.py:1 price.total > src/shop/price.py",
		"src/shop/price.py:4 shop.store > src/shop/store.py",
		"src/shop/price.py:5 tax > src/shop/tax.py",
		"src/shop/price.py:5 total > src/shop/__init__.py",
		"src/shop/store.py:2 shop.tax > src/shop/tax.py",
		"src/shop/deep/a.py:1 price.total > src/shop/price.py",
		"tests/test_shop.py:1 shop.tax > src/shop/tax.py",
		"tests/test_shop.py:1 shop.price > src/shop/price.py",
		"tests/test_shop.py:2 helper > tests/helper.py",
		"tools/one/make.py:1 types > tools/one/types.py",
		"tools/one/make.py:2 price.total > src/shop/price.py",
	}, []string{"src/shop/deep/a.py:3", "src/shop/store.py:3", "src/shop/tax.py:4"})
}

func TestScanReuse(t *testing.T) {
	var cache map[string]entry[string]
	calls := 0
	parse := func(file string, data []byte) string { calls++; return string(data) }
	for _, project := range []map[string]string{
		{"one": "a", "two": "b", "three": "c"},
		{"one": "a", "two": "d", "four": "e"},
	} {
		scan := reuse(&cache, parse)
		for f, data := range project {
			if scan(f, []byte(data)) != data {
				t.Fatal(f)
			}
		}
	}
	if calls != 5 || len(cache) != 3 {
		t.Fatal(calls, len(cache))
	}
}
