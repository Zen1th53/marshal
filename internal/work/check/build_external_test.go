//go:build external

package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real compiler reads the tests too and leaves no file behind.
func TestBuildReadsTheTests(t *testing.T) {
	folder := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.invalid/shop\n\ngo 1.24\n")
	write("main.go", "package main\n\nfunc total(n int) int { return n }\n\nfunc main() { println(total(1)) }\n")
	write("main_test.go", "package main\n\nvar two = total(2)\n")
	var out bytes.Buffer
	command, _ := Build(folder)
	if code := Run(t.Context(), folder, command, &out); code != 0 {
		t.Fatal(code, out.String())
	}
	write("main_test.go", "package main\n\nvar two = total(2, 0)\n")
	if code := Run(t.Context(), folder, command, &out); code == 0 || !Started(code, out.String()) || !strings.Contains(out.String(), "main_test.go:3") {
		t.Fatal(code, out.String())
	}
	if left, _ := os.ReadDir(folder); len(left) != 3 {
		t.Error("left behind", left)
	}
}
