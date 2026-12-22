package redaction_test

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestCommandCredentials(t *testing.T) {
	for name, command := range map[string]string{
		"short":          "curl -u sample:",
		"options":        "curl -fsS -u sample:",
		"attached":       "curl -usample:",
		"long":           "curl --user=sample:",
		"quoted pair":    "curl -u 'sample:two words ",
		"escaped quote":  `curl -u "sample:two\" words `,
		"database":       "DB_PASSWORD='two words ",
		"short database": `db_password="`,
	} {
		t.Run(name, func(t *testing.T) {
			end := ""
			if strings.Contains(command, "'") {
				end = "'"
			} else if strings.Contains(command, `"`) {
				end = `"`
			}
			input := fixtureText("start ", command, "Z", end, " finish")
			kind := redaction.DetectSecret(input)
			if kind == "" || strings.Contains(kind, "Z") {
				t.Fatal("expected a safe credential description")
			}
			for label, mask := range map[string]func(string) string{
				"content": func(s string) string { return redaction.RedactContent(s, nil) },
				"all":     redaction.RedactAll,
				"private": redaction.Private,
			} {
				got := mask(input)
				if strings.Contains(got, "Z") || strings.Contains(got, "two") || strings.Contains(got, "words") ||
					!strings.HasPrefix(got, "start ") || !strings.HasSuffix(got, " finish") {
					t.Errorf("%s left credential text or removed surrounding text", label)
				}
				if label != "content" && (mask(got) != got || redaction.DetectSecret(got) != "") {
					t.Errorf("%s left an unstable redaction", label)
				}
			}
		})
	}
}

func TestCommandCredentialBoundaries(t *testing.T) {
	for _, input := range []string{"curl -u sample", "sort -u sample:value", "curl -U proxy", "DB_PASSWORD", "DB_PASSWORD=", "db_password_hint=ok"} {
		if redaction.DetectSecret(input) != "" || redaction.RedactAll(input) != input {
			t.Error("non-credential changed", input)
		}
	}
}
