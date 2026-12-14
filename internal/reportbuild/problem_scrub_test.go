package reportbuild

import (
	"strings"
	"testing"
)

// The owner's message: a key and a home path inside meaningful text. Only the
// key's value and the path go; the line stays, and each counts once.
func TestScrubProblemKeepsTheLine(t *testing.T) {
	home := "/home/p67tester"
	t.Setenv("HOME", home)
	const key = "sk-FAKEp67abcdef0123456789XYZ"
	msg := "The Board froze after merge. log: OPENAI_API_KEY=" + key + " path " + home + "/src/app/x.go"
	const want = "The Board froze after merge. log: OPENAI_API_KEY=[REDACTED] path ~/…/x.go"

	for name, environ := range map[string][]string{
		"pattern":   {},
		"known env": {"OPENAI_API_KEY=" + key},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: msg, Details: msg, Contact: "me@example.com " + home + "/x.go"}, nil, environ)
			if err != nil {
				t.Fatal(err)
			}
			if d.Payload.Summary != want || d.Payload.Details != want {
				t.Fatalf("summary %q\ndetails %q\nwant    %q", d.Payload.Summary, d.Payload.Details, want)
			}
			if d.Payload.Contact != "me@example.com ~/…/x.go" {
				t.Fatalf("contact %q", d.Payload.Contact)
			}
			// Summary and details hold one key and one path each; the contact one path.
			if d.Removed.Secrets != 2 || d.Removed.Paths != 3 {
				t.Fatalf("removed %+v", d.Removed)
			}
			if body := string(d.Body); strings.Contains(body, key) || strings.Contains(body, home) {
				t.Fatalf("body leaks: %s", body)
			}
			again, err := scrubProblem(d.Payload, nil, environ)
			if err != nil {
				t.Fatal(err)
			}
			if string(again.Body) != string(d.Body) || again.Removed != (ProblemRemoved{}) {
				t.Fatalf("not a fixed point: %+v\n%s\n%s", again.Removed, again.Body, d.Body)
			}
		})
	}

	d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: msg}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Removed.Line(); !strings.HasPrefix(got, "1 secret removed, 1 path removed") {
		t.Fatalf("line %q", got)
	}
}

// A pasted Authorization header keeps its name, colon, spaces and scheme;
// only the token becomes one [REDACTED], in the preview and after the
// send-time scrub, and it counts once.
func TestScrubProblemAuthorizationBearer(t *testing.T) {
	const token = "FAKEp67tok-0123456789abcdefXYZ"
	for name, environ := range map[string][]string{
		"pattern":   {},
		"known env": {"MY_AUTH_TOKEN=" + token},
	} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct{ in, want string }{
				{"Authorization: Bearer " + token, "Authorization: Bearer [REDACTED]"},
				{"curl -H 'Authorization: Bearer " + token + "' failed", "curl -H 'Authorization: Bearer [REDACTED]' failed"},
				{"header authorization:  bearer " + token, "header authorization:  bearer [REDACTED]"},
				{"sent Bearer " + token + " twice", "sent Bearer [REDACTED] twice"},
			} {
				d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: tc.in, Details: "log:\n" + tc.in + "\nend", Contact: tc.in}, nil, environ)
				if err != nil {
					t.Fatal(err)
				}
				// Every field keeps the spacing as entered.
				if d.Payload.Summary != tc.want || d.Payload.Details != "log:\n"+tc.want+"\nend" || d.Payload.Contact != tc.want {
					t.Fatalf("summary %q\ndetails %q\nwant    %q", d.Payload.Summary, d.Payload.Details, tc.want)
				}
				if d.Removed.Secrets != 3 {
					t.Fatalf("%q: removed %+v, want 3 secrets (one per field)", tc.in, d.Removed)
				}
				if strings.Contains(string(d.Body), token) {
					t.Fatalf("body leaks: %s", d.Body)
				}
				again, err := scrubProblem(d.Payload, nil, environ)
				if err != nil {
					t.Fatal(err)
				}
				if string(again.Body) != string(d.Body) || again.Removed != (ProblemRemoved{}) {
					t.Fatalf("not a fixed point: %+v\n%s\n%s", again.Removed, again.Body, d.Body)
				}
			}
		})
	}
}

// An explicit Authorization header loses a short credential too, and only
// the credential; the summary and contact keep repeated spaces as entered.
func TestScrubProblemShortAuthorizationCredential(t *testing.T) {
	const in = "Authorization: Bearer abc123"
	const want = "Authorization: Bearer [REDACTED]"
	spaced := "the  Board   froze: " + in
	spacedWant := "the  Board   froze: " + want
	d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: spaced, Details: in, Contact: "call  me   " + in}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Payload.Summary != spacedWant || d.Payload.Details != want || d.Payload.Contact != "call  me   "+want {
		t.Fatalf("summary %q\ndetails %q\ncontact %q", d.Payload.Summary, d.Payload.Details, d.Payload.Contact)
	}
	if d.Removed.Secrets != 3 {
		t.Fatalf("removed %+v, want 3 secrets (one per field)", d.Removed)
	}
	if strings.Contains(string(d.Body), "abc123") {
		t.Fatalf("body leaks: %s", d.Body)
	}
	again, err := scrubProblem(d.Payload, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(again.Body) != string(d.Body) || again.Removed != (ProblemRemoved{}) {
		t.Fatalf("not a fixed point: %+v\n%s\n%s", again.Removed, again.Body, d.Body)
	}
	// A bare scheme word in prose stays prose.
	d, err = scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: "Bearer auth fails", Details: "use basic setup"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Payload.Summary != "Bearer auth fails" || d.Payload.Details != "use basic setup" || d.Removed.Secrets != 0 {
		t.Fatalf("prose changed: %q %q %+v", d.Payload.Summary, d.Payload.Details, d.Removed)
	}
}

// Any scheme, not only Bearer and Basic: "Authorization: Token abc123" keeps
// the scheme and loses the credential in the preview and at send time.
func TestScrubProblemAuthorizationAnyScheme(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Authorization: Token abc123", "Authorization: Token [REDACTED]"},
		{"Proxy-Authorization: Digest a=\"b\", response=\"c0ffee\"", "Proxy-Authorization: Digest [REDACTED]"},
	} {
		d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: tc.in, Details: "log:\n" + tc.in + "\nend", Contact: tc.in}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if d.Payload.Summary != tc.want || d.Payload.Details != "log:\n"+tc.want+"\nend" || d.Payload.Contact != tc.want {
			t.Fatalf("summary %q\ndetails %q\ncontact %q\nwant    %q", d.Payload.Summary, d.Payload.Details, d.Payload.Contact, tc.want)
		}
		if d.Removed.Secrets != 3 {
			t.Fatalf("removed %+v, want 3 secrets (one per field)", d.Removed)
		}
		if body := string(d.Body); strings.Contains(body, "abc123") || strings.Contains(body, "c0ffee") {
			t.Fatalf("body leaks: %s", body)
		}
		again, err := scrubProblem(d.Payload, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(again.Body) != string(d.Body) || again.Removed != (ProblemRemoved{}) {
			t.Fatalf("not a fixed point: %+v\n%s\n%s", again.Removed, again.Body, d.Body)
		}
	}
}

// A secret on a line of its own still never shows.
func TestScrubProblemSecretAlone(t *testing.T) {
	const key = "sk-FAKEp67abcdef0123456789XYZ"
	d, err := scrubProblem(ProblemPayload{ID: "MR-AB2CD3EF", Summary: "s", Details: "before\n" + key + "\nafter"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(d.Body), key) || !strings.Contains(d.Payload.Details, "before\n") || !strings.Contains(d.Payload.Details, "\nafter") {
		t.Fatalf("details %q", d.Payload.Details)
	}
}
