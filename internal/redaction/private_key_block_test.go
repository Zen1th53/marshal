package redaction_test

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/testutil/racedetector"
)

func keyMarker(kind, edge string) string {
	return "-----" + edge + " " + kind + "PRIVATE" + " KEY-----"
}

func TestRedactAllRemovesPrivateKeyBody(t *testing.T) {
	b64 := strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldY", 1)
	b64b := strings.Repeat("eHl6MDEyMzQ1Njc4OSsvQUJDREVGR0g=", 1)
	begin := func(k string) string { return keyMarker(k, "BEGIN") }
	end := func(k string) string { return keyMarker(k, "END") }
	M := redaction.Marker
	lit := func(s string) string { return strings.ReplaceAll(s, "\n", `\n`) }
	cases := []struct{ name, in, want string }{
		{"complete block", "I found " + begin("OPENSSH ") + "\n" + b64 + "\n" + b64b + "\n" + end("OPENSSH ") + " in id_ed25519. Done.", "I found " + M + " in id_ed25519. Done."},
		{"truncated no end", "key " + begin("RSA ") + "\n" + b64 + "\n" + b64b + "\n\nI could not finish the task.", "key " + M + "\n\nI could not finish the task."},
		{"escaped newlines complete", `json "` + begin("EC ") + `\n` + b64 + `\n` + b64b + `\n` + end("EC ") + `\n" tail`, `json "` + M + `\n" tail`},
		{"escaped newlines truncated", "x " + begin("EC ") + `\n` + b64 + `\n` + b64b + " and then prose", "x " + M + " and then prose"},
		{"begin only", "header only " + begin("") + " is what a key starts with.", "header only " + M + " is what a key starts with."},
		{"two blocks", "two " + begin("") + "\n" + b64 + "\n" + end("") + " mid " + begin("") + "\n" + b64b + "\n" + end("") + " end", "two " + M + " mid " + M + " end"},
		{"unrelated markers kept", "a " + begin("") + ". Keep this (unrelated) text; {\"a\":1}. Then " + begin("") + "\n" + b64 + "\n" + end("") + " end", "a " + M + ". Keep this (unrelated) text; {\"a\":1}. Then " + M + " end"},
		{"encrypted legacy", "enc " + begin("RSA ") + "\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-256-CBC,0123456789ABCDEF\n\n" + b64 + "\n" + end("RSA ") + " tail", "enc " + M + " tail"},
		{"diff form", "+" + begin("") + "\n+" + b64 + "\n+" + end("") + "\n context", "+" + M + "\n context"},
	}
	_ = lit
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := redaction.RedactAll(c.in); got != c.want {
				t.Fatalf("RedactAll = %q\nwant      %q", got, c.want)
			}
		})
	}
}

func TestRedactContentRemovesPrivateKeyBody(t *testing.T) {
	body := "QUJDREVGR0hJSktMTU5PUFFSU1RVVldY"
	in := "see " + keyMarker("", "BEGIN") + "\n" + body + "\n" + keyMarker("", "END") + " ok"
	got := redaction.RedactContent(in, nil)
	if strings.Contains(got, body) || !strings.Contains(got, "[REDACTED PRIVATE KEY]") || !strings.Contains(got, " ok") {
		t.Fatalf("RedactContent = %q", got)
	}
}

func TestPrivateKeyBlockPatternIsLinear(t *testing.T) {
	m := keyMarker("", "BEGIN")
	inputs := []string{
		strings.Repeat(m+" ", 20000),
		m + strings.Repeat("\n \\n", 100000),
		m + strings.Repeat("A", 200000) + strings.Repeat(" ", 100000),
		strings.Repeat(m+strings.Repeat("A", 15)+"\n", 20000),
	}
	start := time.Now()
	for _, in := range inputs {
		redaction.RedactAll(in)
	}
	if d := time.Since(start); d > 10*time.Second*racedetector.Slowdown {
		t.Fatalf("adversarial input took %v", d)
	}
}

// The block is removed in one linear pass; this checks it against the
// regular expression it stands in for, over short random texts built from
// the pieces that matter.
func TestPrivateKeyBlocksMatchReferencePattern(t *testing.T) {
	ref := regexp.MustCompile(`(?i)-----BEGIN(?: [A-Z0-9_-]+)? PRIVATE KEY-----(?:[A-Za-z0-9+/=\s\\:,-]*?-----END(?: [A-Z0-9_-]+)? PRIVATE KEY-----|(?:(?:\s|\\[nr])*[A-Za-z0-9+/=]{16,})*)`)
	pieces := []string{keyMarker("", "BEGIN"), keyMarker("RSA ", "END"), keyMarker("", "END"), "QUJDREVGR0hJSktMTU5PUFFSU1RVVldY", "abc", " ", "\n", `\n`, ". ", "(x)", "+", ":", "a=b,"}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 20000; i++ {
		var sb strings.Builder
		for n := rng.Intn(9); n >= 0; n-- {
			sb.WriteString(pieces[rng.Intn(len(pieces))])
		}
		in := sb.String()
		want := ref.ReplaceAllString(in, redaction.Marker)
		if got := redaction.RedactAll(in); got != want {
			t.Fatalf("input %q\n got %q\nwant %q", in, got, want)
		}
	}
}
