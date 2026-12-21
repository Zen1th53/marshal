package projectid

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// The values were recorded before the function moved here. Running sessions
// are found by names that carry them, so none may change.
func TestPathHashKeepsRecordedValues(t *testing.T) {
	for _, tc := range []struct{ root, want string }{
		{"/synthetic/marshal/project", "d9ac5d06"},
		{"/synthetic/marshal/project/", "d9ac5d06"},
		{"/synthetic/marshal/./other/../project", "d9ac5d06"},
		{"/synthetic/My Project (2)", "0fcbbd9d"},
		{"/synthetic/проект", "b7e711cb"},
		{"/", "8a5edab2"},
		{"relative/project", "27ca12c2"},
	} {
		if got := PathHash(tc.root); got != tc.want {
			t.Errorf("PathHash(%q) = %q, want %q", tc.root, got, tc.want)
		}
	}
}

func TestPathHashFollowsSymlinks(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "real", "project")
	other := filepath.Join(dir, "other")
	for _, d := range []string{real, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"link":      real,
		"chain":     filepath.Join(dir, "link"),
		"parent":    filepath.Join(dir, "real"),
		"elsewhere": other,
		"dangling":  filepath.Join(dir, "missing"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, root, resolved string }{
		{"real path", real, real},
		{"link", filepath.Join(dir, "link"), real},
		{"link with a trailing slash", filepath.Join(dir, "link") + "/", real},
		{"link to a link", filepath.Join(dir, "chain"), real},
		{"linked parent", filepath.Join(dir, "parent", "project"), real},
		{"link to another project", filepath.Join(dir, "elsewhere"), other},
		{"dangling link hashes its own path", filepath.Join(dir, "dangling"), filepath.Join(dir, "dangling")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sum := sha256.Sum256([]byte(tc.resolved))
			if got, want := PathHash(tc.root), hex.EncodeToString(sum[:4]); got != want {
				t.Fatalf("PathHash(%q) = %q, want the hash of %q, %q", tc.root, got, tc.resolved, want)
			}
		})
	}
}
