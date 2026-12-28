package check

import "testing"

func TestACompilerErrorIsNotACommandThatDidNotStart(t *testing.T) {
	for output, started := range map[string]bool{
		"site/label.ts(1,23): error TS2307: Cannot find module './badge' or its corresponding type declarations.":    true,
		"main.go:4:2: no required module provides package example.invalid/x; to add it:\n\tgo get example.invalid/x": true,
		"main.go:4:2: package example.invalid/shop/badge is not in std":                                              true,
		"web/web.go:3:8: open web/badge: no such file or directory":                                                  true,
		"vet: web/web.go:38:33: not enough arguments in call to price.Total":                                         true,
		"sh: go: command not found": false,
	} {
		code := 1
		if !started {
			code = 127
		}
		if Started(code, output) != started {
			t.Errorf("%v for %q", !started, output)
		}
	}
}
