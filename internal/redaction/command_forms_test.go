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

		"after an address":     "curl https://example.test/a?b=c -u sample:",
		"after a host":         "curl example.test:8080/a -u sample:",
		"after a value":        "curl -X POST -o out.txt -u sample:",
		"after a header":       "curl -H 'Accept: a; b' --data \"{\\\"a\\\": 1}\" -u sample:",
		"joined flags":         "curl -sSu sample:",
		"next line":            "curl -s \\\n  https://example.test \\\n  --user sample:",
		"quoted after a value": "curl -X POST --user 'sample:two words ",
		"password in quotes":   "curl -u sample:'two words ",
		"longer name":          "APP_DB_PASSWORD='two words ",
		"attached name":        "docker run -eDB_PASSWORD='two words ",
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
	for _, input := range []string{"curl -u sample", "sort -u sample:value", "curl -U proxy", "DB_PASSWORD", "DB_PASSWORD=", "db_password_hint=ok",
		"curl example.test; sort -u sample:value", "curl example.test | sort -u sample:value", "curl example.test && other -u sample:value",
		"curl example.test\nsort -u sample:value", "we call curl first and then sort -u sample:value", "curl -X POST https://example.test/a:b",
		"curl -d 'x -u a:b' example.test"} {
		if redaction.DetectSecret(input) != "" || redaction.RedactAll(input) != input {
			t.Error("non-credential changed", input)
		}
	}
}

// A tool call or its result can be recorded as JSON, where the quotes of a
// command are escaped.
func TestCommandCredentialsInsideJSON(t *testing.T) {
	for _, form := range []string{
		`{"command":"curl -u \"sample:two wordsZ\" example.test"}`,
		`{"command":"curl -X POST -H \"A: b\" -u \"sample:two wordsZ\" example.test"}`,
		`{"command":"DB_PASSWORD=\"two wordsZ\" run"}`,
		`{"DB_PASSWORD": "two wordsZ", "other": 1}`,
		`"{\"DB_PASSWORD\":\"two wordsZ\",\"other\":1}"`,
	} {
		input := fixtureText(form)
		if redaction.DetectSecret(input) == "" {
			t.Errorf("not recognized: %s", form)
		}
		for label, mask := range map[string]func(string) string{
			"content": func(s string) string { return redaction.RedactContent(s, nil) },
			"all":     redaction.RedactAll,
			"private": redaction.Private,
		} {
			got := mask(input)
			if strings.Contains(got, "Z") || strings.Contains(got, "two") || strings.Contains(got, "words") {
				t.Errorf("%s left credential text of %s: %s", label, form, got)
			}
			if label != "content" && mask(got) != got {
				t.Errorf("%s is not stable for %s", label, form)
			}
		}
	}
}

func TestEveryCurlUserOptionIsMasked(t *testing.T) {
	input := fixtureText("curl -u one:Z https://example.test --next -u two:Z https://example.test")
	if got := redaction.RedactAll(input); strings.Contains(got, "Z") || strings.Count(got, "https://example.test") != 2 {
		t.Fatalf("got %s", got)
	}
}
