package clean

import (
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
