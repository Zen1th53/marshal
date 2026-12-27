package opennode

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	first  = `{"project_id":"PROJECT-1","recorded_root":"/x"}`
	copied = `{"project_id":"PROJECT-1","copy_id":"PROJECT-9"}`
	second = `{"project_id":"PROJECT-2"}`
)

// Which project a folder holds is decided by its place and by the marker an
// earlier Marshal left in it. No screen shows this rule.
func TestWhichProject(t *testing.T) {
	cases := map[string]struct {
		marker string           // in folder "a" when it is first opened
		change func(dir string) // between the two openings
		then   string           // the folder opened second
		same   bool             // is it the project of "a"?
	}{
		"same folder":                 {"", func(string) {}, "a", true},
		"same folder, marked":         {first, func(string) {}, "a", true},
		"marker appears":              {"", func(d string) { mark(d+"/a", first) }, "a", true},
		"marker breaks":               {first, func(d string) { mark(d+"/a", "{") }, "a", true},
		"copy adopted in place":       {first, func(d string) { mark(d+"/a", copied) }, "a", true},
		"another project came":        {first, func(d string) { mark(d+"/a", second) }, "a", false},
		"moved":                       {first, func(d string) { os.Rename(d+"/a", d+"/b") }, "b", true},
		"moved without a marker":      {"", func(d string) { os.Rename(d+"/a", d+"/b") }, "b", true},
		"moved, a new one in place":   {"", func(d string) { os.Rename(d+"/a", d+"/b"); os.Mkdir(d+"/a", 0o700) }, "b", true},
		"moved, marked as another":    {first, func(d string) { os.Rename(d+"/a", d+"/b"); mark(d+"/b", second) }, "b", false},
		"removed, another one made":   {"", func(d string) { os.RemoveAll(d + "/a"); os.Mkdir(d+"/b", 0o700) }, "b", false},
		"removed and made again":      {"", func(d string) { os.RemoveAll(d + "/a"); os.Mkdir(d+"/a", 0o700) }, "a", true},
		"copy without a marker":       {"", func(d string) { os.CopyFS(d+"/b", os.DirFS(d+"/a")) }, "b", false},
		"copy, original still there":  {first, func(d string) { mark(d+"/b", first) }, "b", false},
		"another folder, both marked": {first, func(d string) { mark(d+"/b", second) }, "b", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			user, dir := t.TempDir(), t.TempDir()
			if c.marker == "" && c.then == "b" && c.same && signOf(user) == "" {
				t.Skip("this disk does not say when a folder was made")
			}
			os.Mkdir(user+"/a", 0o700)
			if c.marker != "" {
				mark(user+"/a", c.marker)
			}
			before, err := Open(dir, user+"/a")
			if err != nil {
				t.Fatal(err)
			}
			c.change(user)
			after, err := Open(dir, filepath.Join(user, c.then))
			if err != nil {
				t.Fatal(err)
			}
			if (before.ID == after.ID) != c.same {
				t.Errorf("same project: %v, want %v", before.ID == after.ID, c.same)
			}
			again, err := Open(dir, filepath.Join(user, c.then))
			if err != nil || again.ID != after.ID {
				t.Errorf("opened again: %v %v, want %v", again.ID, err, after.ID)
			}
		})
	}
}

func mark(folder, text string) {
	os.MkdirAll(folder+"/.marshal", 0o700)
	os.WriteFile(folder+"/.marshal/project.json", []byte(text), 0o600)
}
