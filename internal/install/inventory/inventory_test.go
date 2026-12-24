package inventory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// put makes a file with its folders.
func put(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestList(t *testing.T) {
	folder := t.TempDir()
	codex := filepath.Join(folder, "node/22.0.0/lib/node_modules/@openai/codex")
	put(t, filepath.Join(codex, "package.json"), `{"name":"@openai/codex","version":"0.9.1"}`)
	places := map[string]string{
		"git": "/x/git", "node": "/x/node", "apt-get": "/x/apt-get", "brew": "/x/brew",
		"claude": put(t, filepath.Join(folder, "share/claude/versions/2.1.0"), ""),
		"codex":  put(t, filepath.Join(codex, "bin/codex.js"), ""),
		"agy":    put(t, filepath.Join(folder, "installs/other/1.2.3/bin/agy"), ""),
	}
	c := Computer{
		System: "linux", Processor: "amd64",
		Release: []string{"/not/there", put(t, filepath.Join(folder, "os-release"), "ID=x\nPRETTY_NAME=\"Some Linux 12\"\n")},
		Look: func(name string) (string, error) {
			if place, ok := places[name]; ok {
				return place, nil
			}
			return "", exec.ErrNotFound
		},
		Run: func(_ context.Context, program string, args ...string) (string, error) {
			switch program {
			case "/x/git":
				return "git version 2.43.0\n", nil
			case "/x/node":
				return "v20.1.0\n", nil
			}
			t.Errorf("%s was started", program)
			return "", exec.ErrNotFound
		},
	}
	engines := []Engine{{"Claude Code", true, "0.4.0"}, {"Codex", true, ""}, {"Antigravity", true, ""}, {"Another", false, ""}}
	var got []string
	for _, i := range c.List(t.Context(), true, engines) {
		got = append(got, i.Name+": "+i.Value)
		if (i.Problem != "") != (i.Name == "Node.js" || i.Name == "npm") || (i.Problem == "") != (i.Web == "") || i.From == "" {
			t.Errorf("%+v", i)
		}
	}
	want := []string{
		"System: Some Linux 12, amd64", "Package manager: apt-get", "Git: 2.43.0", "Node.js: 20.1.0", "npm: not there",
		"Claude Code: 2.1.0", "Connection to Claude Code: 0.4.0", "Codex: 0.9.1", "Antigravity: there, version not known", "Another: not there",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}

	delete(places, "node") // and git is one that does not work
	if list := c.List(t.Context(), false, nil); list[2].Value != notThere || list[2].Web == "" || list[3].Web == "" {
		t.Errorf("%+v", list)
	}
}
