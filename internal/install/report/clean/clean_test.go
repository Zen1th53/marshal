package clean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsGo(t *testing.T) {
	key := strings.Repeat("aB3_-", 9)[:43]
	for text, want := range map[string]string{
		"\x1b[31mred\x1b[0m":            "red",
		"curl -u me:two Z":              "curl -u [removed] Z",
		"http://127.0.0.1:80/?t=" + key: "http://127.0.0.1:80/?t=[removed]",
		"\x1b[2m/?t=" + key[:9] + "\x1b[0m\r\n\x1b[2m" + key[9:] + "\x1b[0m": "/?t=[removed]",
		`APP_DB_PASSWORD="two \" words" end`:                                 `APP_DB_PASSWORD=[removed] end`,
		`"{\"DB_PASSWORD\":\"two words\",\"other\":1}"`:                      `"{\"DB_PASSWORD\":[removed],\"other\":1}"`,
		"sort -u a:b, a password is needed":                                  "sort -u a:b, a password is needed",
	} {
		if got := Text(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}

func TestNestedHomeAlias(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", alias)
	if got := Text(alias + "/file " + dir + "/file"); got != "~/file ~/file" {
		t.Error("part of the home path remains")
	}
}
