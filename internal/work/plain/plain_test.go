package plain

import "testing"

func TestText(t *testing.T) {
	folders := append(Folders("/w/demo-1/7", "app", "/home/me/demo/app"), Folders("/home/me/demo/app", "", "/home/me/demo/app")...)
	for _, c := range []struct{ in, want string }{
		{"I added `Count()` in [store/store.go](/w/demo-1/7/app/store/store.go).\n\n\n\n`go test ./...` ran.", "I added Count() in store/store.go.\n\ngo test ./... ran."},
		{"[store.go](/w/demo-1/7/app/store/store.go:12), [`store.go`](</w/demo-1/7/app/store/store.go#L3-L4>)", "store/store.go:12, store/store.go:3-4"},
		{"[the shop](/w/demo-1/7/app/my%20shop.go#L3) and [store.go:9](store.go)", "the shop (my shop.go:3) and store.go:9"},
		{"See [the pages](https://example.org/a_b) and [https://example.org](https://example.org).", "See the pages (https://example.org/a_b) and https://example.org."},
		{"In /w/demo-1/7/app. Also /w/demo-1/7/go.mod, file:///w/demo-1/7/app/a.go:3 and `/home/me/demo/app/b.go`", "In app. Also ../go.mod, a.go:3 and b.go"},
		{"/w/demo-1/77/a.go /w/demo-1/7/app.old/x /x/w/demo-1/7/app/a", "/w/demo-1/77/a.go ../app.old/x /x/w/demo-1/7/app/a"},
		{"## Done ##\n* **Count**: *new*\n  * ***all*** of `__init__`", "Done\n- Count: new\n  - all of __init__"},
		{"**/*.go and **/*.ts, *.go,*.js, 2 * 3 * 4, x**y**z, __init__.py, f[0](a.b), (*T).A(*U)", "**/*.go and **/*.ts, *.go,*.js, 2 * 3 * 4, x**y**z, __init__.py, f[0](a.b), (*T).A(*U)"},
		{"请**注意**这里,在/w/demo-1/7/app/a.go里", "请注意这里,在a.go里"},
		{"Ran:\n```sh\n# all **/x `y`\ncat /w/demo-1/7/app/a.go\n```\nDone ` here", "Ran:\n# all **/x `y`\ncat a.go\nDone ` here"},
		{"``a`b`` ![a picture](img/a.png) [ ] open [x] (closed)", "a`b a picture (img/a.png) [ ] open [x] (closed)"},
		{"", ""},
	} {
		got := Text(c.in, folders)
		if got != c.want {
			t.Errorf("%q\nbecame %q\nnot    %q", c.in, got, c.want)
		}
	}
}
