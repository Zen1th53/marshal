package played

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestInterruptedEdit(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "note")
	const old = "first"
	const next = "second version"
	if err := os.WriteFile(path, []byte(old), 0700); err != nil {
		t.Fatal(err)
	}
	restart := func() *turn { return &turn{Agent: &Agent{folder: folder}, ctx: t.Context()} }
	for i := 0; i < len(next); i++ {
		body := io.MultiReader(strings.NewReader(next[:i]), iotest.ErrReader(io.ErrUnexpectedEOF))
		if why := restart().edit("note", old, false, body); why != cannotWrite {
			t.Fatal(i, why)
		}
		if got, why := restart().read("note"); got != old || why != "" {
			t.Fatal(i, got, why)
		}
	}
	results := make(chan string, 2)
	for _, text := range []string{next, "other"} {
		go func() { results <- restart().edit("note", old, false, strings.NewReader(text)) }()
	}
	if a, b := <-results, <-results; (a == "") == (b == "") {
		t.Fatal(a, b)
	}
	if got, _ := restart().read("note"); got != next && got != "other" {
		t.Fatal(got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
	if why := restart().edit("note", "", true, strings.NewReader(old)); why != changed {
		t.Fatal(why)
	}
	if why := restart().edit("note/child", "", true, strings.NewReader(old)); why != cannotWrite {
		t.Fatal(why)
	}
}

func TestScriptRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quiet.play")
	data, _ := scripts.ReadFile("quiet.play")
	for i := range len(data) {
		if err := os.WriteFile(path, data[:i], 0600); err != nil {
			t.Fatal(err)
		}
		if err := writeNew(path, data); !errors.Is(err, os.ErrExist) {
			t.Fatal(i, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data[:i]) {
			t.Fatal(i, err)
		}
	}
	if err := os.WriteFile(path, append(bytes.Clone(data), 0xff), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := new(Stage).Read(path); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatal(err)
	}
}
