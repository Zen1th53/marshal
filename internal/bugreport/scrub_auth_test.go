package bugreport

import (
	"strings"
	"testing"
)

// An explicit Authorization or Proxy-Authorization header loses its whole
// credential whatever the scheme and length; the header name, colon,
// spacing and the scheme word stay as written, and other lines are kept.
// The scheme names are examples only: none is special-cased.
func TestScrubExplicitAuthorizationHeaders(t *testing.T) {
	const long = "FAKEp67-0123456789abcdefghijklmnopqrstuvwxyzXYZ"
	for _, tc := range []struct {
		name, in, want string
		secrets        []string // must not survive
	}{
		{"token short", "Authorization: Token abc123", "Authorization: Token [REDACTED secret]", []string{"abc123"}},
		{"token long", "Authorization: Token " + long, "Authorization: Token [REDACTED secret]", []string{long}},
		{"digest multi-part", `Authorization: Digest username="bob", realm="x", nonce="n0nce", response="6629fae4"`, "Authorization: Digest [REDACTED secret]", []string{"bob", "n0nce", "6629fae4"}},
		{"negotiate", "Authorization: Negotiate YIIGhgYGKwYBBQUCoIIGejCCBnag", "Authorization: Negotiate [REDACTED secret]", []string{"YIIGhgYGKwYBBQUCoIIGejCCBnag"}},
		{"aws4 multi-part", "Authorization: AWS4-HMAC-SHA256 Credential=AKFAKE/20261214/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=fe5f80f7", "Authorization: AWS4-HMAC-SHA256 [REDACTED secret]", []string{"AKFAKE", "fe5f80f7", "SignedHeaders"}},
		{"apikey", "Authorization: ApiKey k1", "Authorization: ApiKey [REDACTED secret]", []string{"k1"}},
		{"custom scheme", "Authorization: X-Acme-Auth zz9", "Authorization: X-Acme-Auth [REDACTED secret]", []string{"zz9"}},
		{"bearer short", "Authorization: Bearer abc123", "Authorization: Bearer [REDACTED secret]", []string{"abc123"}},
		{"basic", "Authorization: Basic dXNlcjpwYXNz", "Authorization: Basic [REDACTED secret]", []string{"dXNlcjpwYXNz"}},
		{"bare single short", "Authorization: q7", "Authorization: [REDACTED secret]", []string{"q7"}},
		{"bare single long", "Authorization: " + long, "Authorization: [REDACTED secret]", []string{long}},
		{"proxy token", "Proxy-Authorization: Token abc123", "Proxy-Authorization: Token [REDACTED secret]", []string{"abc123"}},
		{"proxy bare", "Proxy-Authorization: s3cr", "Proxy-Authorization: [REDACTED secret]", []string{"s3cr"}},
		{"mixed case name and scheme", "aUtHoRiZaTiOn: tOkEn AbC123", "aUtHoRiZaTiOn: tOkEn [REDACTED secret]", []string{"AbC123"}},
		{"mixed case proxy", "PROXY-authorization: Digest a=1, b=2", "PROXY-authorization: Digest [REDACTED secret]", []string{"a=1", "b=2"}},
		{"spacing kept", "Authorization :  Token   abc123", "Authorization :  Token   [REDACTED secret]", []string{"abc123"}},
		{"quoted curl header", "curl -H 'Authorization: Token abc123' failed", "curl -H 'Authorization: Token [REDACTED secret]' failed", []string{"abc123"}},
		{"json value", `{"Authorization": "Token abc123", "x": 1}`, `{"Authorization": "Token [REDACTED secret]", "x": 1}`, []string{"abc123"}},
		{"json escaped quotes", `{"Authorization":"Digest username=\"bob\", response=\"6629fae4\""} next`, `{"Authorization":"Digest [REDACTED secret]"} next`, []string{"bob", "6629fae4"}},
		{"curl escaped quotes", `curl -H "Authorization: Digest username=\"bob\", response=\"6629fae4\"" -v`, `curl -H "Authorization: Digest [REDACTED secret]" -v`, []string{"bob", "6629fae4"}},
		{"other lines kept", "before\nAuthorization: Token abc123\nafter line", "before\nAuthorization: Token [REDACTED secret]\nafter line", []string{"abc123"}},
		{"no value", "the Authorization:\nnext", "the Authorization:\nnext", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScrubber(nil, nil)
			got := s.Text(tc.in)
			if got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(got, secret) {
					t.Fatalf("%q left visible in %q", secret, got)
				}
			}
			wantCount := 1
			if tc.secrets == nil {
				wantCount = 0
			}
			if n, _, _ := s.Removed(); n != wantCount {
				t.Fatalf("removed %d secrets, want %d (%+v)", n, wantCount, s.Counts)
			}
			// Scrubbing the result again changes nothing and counts nothing.
			again := NewScrubber(nil, nil)
			if out := again.Text(got); out != got {
				t.Fatalf("not a fixed point:\n%q\n%q", got, out)
			}
			if n, _, _ := again.Removed(); n != 0 {
				t.Fatalf("rescrub counted %d", n)
			}
		})
	}
}

func TestScrubBoardLinkAcrossPaneBorders(t *testing.T) {
	text := "http://127.0.0.1:4242/?t │\n│ =" + strings.Repeat("Z", 20) + " │\n│ " + strings.Repeat("Z", 23) + "#architecture/r=PRIVATE"
	if got := NewScrubber(nil, nil).Text(text); strings.Contains(got, "Z") || strings.Contains(got, "PRIVATE") {
		t.Fatal("private link in bug report")
	}
}
