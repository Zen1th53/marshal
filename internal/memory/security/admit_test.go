package security

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Secrets used across the edition tests. Each is recognized by a detector.
var redactionSamples = []struct{ text, secret string }{
	{"deploy with token=ghp_" + "abcdefghijklmnopqrstuvwxyz0123 now", "ghp_" + "abcdefghijklmnopqrstuvwxyz0123"},
	{"key sk-ant-" + "abcdefghijklmnopqrstuvwx in config", "sk-ant-" + "abcdefghijklmnopqrstuvwx"},
	{"password=hunter2 for the dev db", "hunter2"},
	{"api_key: Zx9QvB7mLp2Rt5Wk", "Zx9QvB7mLp2Rt5Wk"},
	{"db at postgres://app:s3cretpw@localhost:5432/app", "s3cretpw"},
	{"Authorization: Bearer abcdefghij0123456789", "abcdefghij0123456789"},
	{"AKIA" + "ABCDEFGHIJKLMNOP is the key id", "AKIA" + "ABCDEFGHIJKLMNOP"},
	{"-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----", "BEGIN RSA PRIVATE KEY"},
	{"jwt eyJhbGciOiJIUzI1NiJ9" + ".eyJzdWIiOiIxMjM0NTYifQ.abcdefghijklmnop", "eyJhbGciOiJIUzI1NiJ9" + ""},
}

func TestRedactRemovesEverySecretAndPassesTheScan(t *testing.T) {
	fw := NewFirewall(FirewallConfig{})
	for _, sample := range redactionSamples {
		if fw.ScanText(sample.text) == nil {
			t.Fatalf("sample not detected: %q", sample.text)
		}
		out, r := fw.Redact(sample.text)
		if !r.Applied() || strings.Contains(out, sample.secret) || fw.ScanText(out) != nil {
			t.Fatalf("redaction incomplete: %q -> %q (%v)", sample.text, out, r.Kinds)
		}
		if !strings.Contains(out, redaction.Marker) {
			t.Fatalf("no marker: %q", out)
		}
		for _, kind := range r.Kinds {
			if strings.Contains(kind, sample.secret) {
				t.Fatal("redaction kind echoes the secret")
			}
		}
	}
	clean := "an ordinary sentence about tokens and keys"
	if out, r := fw.Redact(clean); out != clean || r.Applied() {
		t.Fatal("clean text changed")
	}
}

func TestRedactJSONKeepsValidJSON(t *testing.T) {
	fw := NewFirewall(FirewallConfig{})
	raw, _ := json.Marshal(map[string]any{"note": "password=hunter2", "list": []any{"x", "ghp_" + "abcdefghijklmnopqrstuvwxyz0123"}, "n": 3})
	out, r, err := fw.RedactJSON(raw)
	if err != nil || !r.Applied() || !json.Valid(out) || fw.ScanText(string(out)) != nil || strings.Contains(string(out), "hunter2") {
		t.Fatalf("%s %v %v", out, r, err)
	}
	same, r, err := fw.RedactJSON([]byte(`{"a":"b"}`))
	if err != nil || r.Applied() || string(same) != `{"a":"b"}` {
		t.Fatal("clean JSON changed")
	}
}

func TestRedactKeepsProviderError(t *testing.T) {
	fw := &Firewall{}
	const input = "401 unauthorized: sign in to check your quota (token: sk-exampletestcredential1234567890)"
	const want = "401 unauthorized: sign in to check your quota (token: [REDACTED secret])"
	if got, r := fw.Redact(input); got != want || !r.Applied() {
		t.Fatalf("redaction = %q, %v", got, r.Kinds)
	}
	if got, r := fw.Redact(want); got != want || r.Applied() {
		t.Fatalf("already masked = %q, %v", got, r.Kinds)
	}
	for _, input := range []string{want + " token: abc", "token: [REDACTEDfake]", "token: [REDACTED secret]suffix", `password="[REDACTED secret] extra"`} {
		if fw.ScanText(input) == nil {
			t.Fatalf("missed a secret in %q", input)
		}
	}
}

func TestWrappedBoardLinkAdmission(t *testing.T) {
	fw := NewFirewall(FirewallConfig{})
	link := "http://127.0.0.1:12345/?t=" + strings.Repeat("X", 43) + "#architecture/r=report"
	const masked = "See http://127.0.0.1:12345/?t=… now"
	for i := 1; i < len(link); i++ {
		text := "See " + link[:i] + " │\r\n│ " + link[i:] + " now"
		for _, record := range []model.MemoryRecordV2{{Body: text}, {ExtMeta: map[string]any{"transcript": text}}} {
			out, meta, err := fw.AdmitRecord(t.Context(), record)
			if RedactsSecrets {
				if err != nil || !meta.Applied() || (out.Body != masked && out.ExtMeta["transcript"] != masked) {
					t.Errorf("split %d was not masked", i)
				}
			} else if err == nil {
				t.Errorf("split %d admitted", i)
			}
		}
	}
}
