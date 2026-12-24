package command

import (
	"strings"
	"testing"
)

func TestCurlUsers(t *testing.T) {
	for _, line := range []string{
		"curl -u sample:Z", "curl -fsS -u sample:Z end", "curl -usample:Z end", "curl --user=sample:Z end",
		"curl -u 'sample:two Z' end", `curl -u "sample:two\" Z" end`, "curl -u sample:'two Z' end",
		"curl https://example.test/a?b=c -u sample:Z end", "curl -X POST -o out.txt -u sample:Z end",
		"curl -sSu sample:Z end", "curl -s \\\n  https://example.test \\\n  --user sample:Z end",
		`{"command":"curl -u \"sample:two Z\" end"}`,
		"curl -u one:Z https://example.test --next -u two:Z https://example.test end",
	} {
		got := Text(line, "[removed]")
		if strings.Contains(got, "Z") || strings.Contains(got, "two") || strings.Contains(line, "end") && !strings.Contains(got, "end") {
			t.Errorf("%q became %q", line, got)
		}
	}
}

func TestOtherTextStays(t *testing.T) {
	for _, line := range []string{
		"curl -u sample", "sort -u sample:value", "curl example.test; sort -u sample:value",
		"curl example.test | sort -u sample:value", "curl example.test\nsort -u sample:value",
		"we call curl first and then sort -u sample:value", "curl -X POST https://example.test/a:b",
		"curl -d 'x -u a:b' example.test",
	} {
		if got := Text(line, "[removed]"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}
