package redaction_test

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestIdempotentAndCutJSON(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	m := redaction.Marker
	for _, tc := range []struct{ name, in, want string }{
		// (a) markers are never matched again
		{"a1", "password=\nfoo", "password=\n " + m},
		{"a2", "token: " + m + " rest", "token: " + m + " rest"},
		{"a3", "api_key=[REDACTED] and password: " + m, "api_key=[REDACTED] and password: " + m},
		{"a4", "the default password=hunter2", "the default password " + m},
		{"a5", "machine h password=x", "machine h password " + m},
		// (b) cut JSON
		{"b3", `{"cwd":"\/srv\/u\/alice\/x","a":`, `{"cwd":"~\/x","a":`},
		{"c8", `["--token","A","--password","B"`, `["--token","[redacted]","--password","[redacted]"`},
		{"b1", `{"cwd":"\/home\/carol\/x","a":`, `{"cwd":"~\/x","a":`},
		{"b2", `{"mail":"bob@example.com","a":`, `{"mail":"<email>","a":`},
		// (c) arrays
		{"c1", `["--token","VALUE"]`, `["--token","[redacted]"]`},
		{"c2", `["--token","--local"]`, `["--token","--local"]`},
		{"c3", `["--name","VALUE"]`, `["--name","VALUE"]`},
		{"c4", `["--token","-abc"]`, `["--token","[redacted]"]`},
		{"c5", `{"flag":"--token","value":"abc"}`, `{"flag":"--token","value":"abc"}`},
		{"c6", `["--token","VALUE","x`, `["--token","[redacted]","x`},
		{"c7", `{"flag":"--token","value":"abc`, `{"flag":"--token","value":"abc`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := redaction.Private(tc.in)
			if got != tc.want {
				t.Fatalf("Private(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := redaction.Private(got); again != got {
				t.Fatalf("Private not idempotent: %q then %q", got, again)
			}
			all := redaction.RedactAll(tc.in)
			if again := redaction.RedactAll(all); again != all {
				t.Fatalf("RedactAll not idempotent: %q then %q", all, again)
			}
		})
	}
}
