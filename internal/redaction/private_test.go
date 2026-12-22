package redaction_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestPrivate(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	bt := func(s string) string { return strings.ReplaceAll(s, "¦", "`") }
	for _, tc := range []struct{ name, in, want string }{
		{"1", `tool --token="alpha\"bravo"`, `tool --token=[redacted]`},
		{"2", `run --token "alpha\"bravo" now`, `run --token [redacted] now`},
		{"3", `tool --token s3cr3t --local`, `tool --token [redacted] --local`},
		{"4", `tool --email bob@example.com`, `tool --email [redacted]`},
		{"5", `"--token=alpha\"bravo"`, `"--token=[redacted]"`},
		{"6", bt("I ran ¦tool --api-key=k1 x¦."), bt("I ran ¦tool --api-key=[redacted] x¦.")},
		{"7", `'--token=a'\''b'`, `'--token=[redacted]'`},
		{"8", `(tool --email=fixture-address /srv/u/alice/bin)`, `(tool --email=[redacted] ~/bin)`},
		{"9", `--token="abc def`, `--token=[redacted]`},
		{"10", `--api-key=sk-ant-abcdefghijklmnopqrstu`, `--api-key=[redacted]`},
		{"11", `password=hunter2`, `password ` + redaction.Marker},
		{"12", `--author=Bob --local --tokenizer=x`, `--author=Bob --local --tokenizer=x`},
		{"13", `The file is unchanged.`, `The file is unchanged.`},
		{"14", `contact bob.smith+x@mail.example.org today`, `contact <email> today`},
		{"15", `bo…@gmail.com`, `bo…@gmail.com`},
		{"16", `/srv/u/alice/x and /srv/u/alice-other/bin`, `~/x and /srv/u/alice-other/bin`},
		{"17", `/Users/bob/p /home/carol`, `~/p ~`},
		{"18", `--paths=/srv/u/alice/one:/opt/bin:/srv/u/alice/two`, `--paths=~/one:/opt/bin:~/two`},
		{"21", `{"cwd":"\/srv\/u\/alice\/proj","n":1}`, `{"cwd":"~/proj","n":1}`},
		{"22", `{"a":"b&c"}`, `{"a":"b&c"}`},
		{"23", `{"text":"--token=\"a\\\"b`, `{"text":"--token=[redacted]`},
		{"23a", `"/srv/u/alice/test tools/vmtest" "--email-address=fixture address" --token=fixture-token`, `"~/test tools/vmtest" "--email-address=[redacted]" --token=[redacted]`},
		{"23b", `Denied: "/srv/u/alice/bin --token=fixture-value"`, `Denied: "~/bin --token=[redacted]"`},
		{"23c", bt("I couldn't run ¦tool /srv/u/alice/bin --email=fixture-address --token=fixture-value someone@example.test¦."), bt("I couldn't run ¦tool ~/bin --email=[redacted] --token=[redacted] <email>¦.")},
		{"23d", `Bash {"command":"tool --token abc"}`, `Bash {"command":"tool --token [redacted]"}`},
		{"23e", `Denied: tool --token="fixture value" "/srv/u/alice/with space"`, `Denied: tool --token=[redacted] "~/with space"`},
		{"25", `web/src/home/index.ts, app/Users/list.go`, `web/src/home/index.ts, app/Users/list.go`},
		{"26", `/Users/alice/x`, `~/x`},
		{"27", ` /home/bob/y`, ` ~/y`},
		{"28", `"/Users/alice"`, `"~"`},
		{"29", `cd=/home/bob`, `cd=~`},
		{"30", `src/Users/alice`, `src/Users/alice`},
		{"31", `/Users/alice /home/bob`, `~ ~`},
		{"32", `{"cwd":"web\/src\/home\/index.ts","a":`, `{"cwd":"web\/src\/home\/index.ts","a":`},
		{"24", "see " + keyMarker("", "BEGIN") + "\nQUJDREVGR0hJSktMTU5PUFFSU1RVVldY\n" + keyMarker("", "END") + " ok", "see " + redaction.Marker + " ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := redaction.Private(tc.in)
			if got != tc.want {
				t.Errorf("Private(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := redaction.Private(got); again != got {
				t.Errorf("not idempotent: %q then %q", got, again)
			}
		})
	}
}

func TestPrivateJSON(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	assistant := `{"type":"assistant","message":{"content":[{"type":"text","text":"use --token=\"alpha\\\"bravo\" ok"}]}}`
	result := `{"type":"result","result":"Denied: tool --token=fixture-value","permission_denials":[{"tool_name":"Bash","tool_input":{"command":"tool --token short"}}]}`
	got := redaction.Private(assistant)
	var v struct {
		Message struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal([]byte(got), &v); err != nil || v.Message.Content[0].Text != `use --token=[redacted] ok` || strings.Contains(got, "bravo") {
		t.Errorf("row 19: %q (%v)", got, err)
	}
	got = redaction.Private(result)
	if !json.Valid([]byte(got)) || strings.Contains(got, "fixture-value") || strings.Contains(got, "short") || strings.Index(got, `"type"`) > strings.Index(got, `"result"`) || strings.Index(got, `"result"`) > strings.Index(got, `"permission_denials"`) {
		t.Errorf("row 20: %q", got)
	}
	if again := redaction.Private(got); again != got {
		t.Errorf("not idempotent: %q", again)
	}
}

func TestPrivateHomeSkipped(t *testing.T) {
	for _, home := range []string{"/", ""} {
		t.Setenv("HOME", home)
		in := "/x/y and /home/bob"
		if got := redaction.Private(in); got != "/x/y and ~" {
			t.Errorf("HOME=%q: %q", home, got)
		}
	}
}

func TestDiagnosticStripsControlsBeforeMasking(t *testing.T) {
	got := redaction.Diagnostic("failed\u202e\x1b\u009b ghp_abc\u2066defghijklmnopqrst\nnext")
	if !strings.HasPrefix(got, "failed ") || !strings.HasSuffix(got, "\nnext") || strings.Contains(got, "abcdef") || strings.ContainsAny(got, "\u2066\u202e\x1b\u009b") {
		t.Fatalf("diagnostic = %q", got)
	}
}

func TestPrivateWithoutHome(t *testing.T) {
	const input = `{"nested":"[\"/srv/test-home/src\",\"--token\",\"synthetic-value\",\"/home/example/src\"]"}`
	const want = `{"nested":"[\"/srv/test-home/src\",\"--token\",\"[redacted]\",\"~/src\"]"}`
	for _, home := range []string{"/srv/test-home/", "/srv/other"} {
		t.Setenv("HOME", home)
		if redaction.PrivateWithoutHome(input) != want {
			t.Error("nested masking must be independent of HOME")
		}
		exact := want
		if home == "/srv/test-home/" {
			exact = strings.Replace(want, "/srv/test-home", "~", 1)
		}
		if redaction.Private(input) != exact {
			t.Error("Private must still mask the exact home in nested strings")
		}
	}
}
