package webboard

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// tokenParam is the regular expression the frame body was redacted with
// before redactTokenParams: a private link's key in free text ("?token=…",
// "&t=…"), as JSON writes it (& is &). It stays here as the oracle.
var tokenParam = regexp.MustCompile(`((?:[?&]|\\u0026)(?:token|t)=)[A-Za-z0-9_.~%-]+`)

func oracleRedact(body []byte) []byte { return tokenParam.ReplaceAll(body, []byte("${1}…")) }

func TestRedactTokenParamsMatchesRegexp(t *testing.T) {
	cases := []string{
		"", "=", "t=", "?t=", "?t=a", "&t=a", `&t=a`, `\\u0026t=abc`, "?token=abc", "&token=abc", `&token=x.y~z%2F-_`,
		"x?t=", "?t=?t=abc", "?t=token=x", "?xt=abc", "?tok=abc", "token=abc", "?token=", "?token==a", "a?t=b&t=c&token=d",
		`"http://127.0.0.1:1/?token=7964deadbeef462b"`, `"see http://localhost:1/?x=1&t=7964deadbeef462b now"`,
		"?t=abc\\u003c", "?t=ab cd", "?T=abc", "?TOKEN=abc", `u0026t=a`, `&xt=a`, "?t=…", "é?t=é", "?t=a…?t=b",
	}
	for _, c := range cases {
		if got, want := string(redactTokenParams([]byte(c))), string(oracleRedact([]byte(c))); got != want {
			t.Errorf("%q: got %q, the regexp gives %q", c, got, want)
		}
	}
	// Random strings over the bytes that matter.
	pieces := []string{"?", "&", `\`, "u", "0026", `&`, "t", "token", "=", "a", "Z", "9", "_", ".", "~", "%", "-", `"`, " ", "…", "o", "k", "e", "n", ":", "/"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 200000 {
		var b strings.Builder
		for range r.IntN(24) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		c := b.String()
		if got, want := string(redactTokenParams([]byte(c))), string(oracleRedact([]byte(c))); got != want {
			t.Fatalf("%q: got %q, the regexp gives %q", c, got, want)
		}
	}
}

func FuzzRedactTokenParams(f *testing.F) {
	for _, seed := range []string{"?t=abc", `&token=x`, "a&t=b?token=c", "?t=?t=a", "?t=token=x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := string(redactTokenParams([]byte(s))), string(oracleRedact([]byte(s))); got != want {
			t.Fatalf("%q: got %q, the regexp gives %q", s, got, want)
		}
	})
}

// fillStrings sets every string the frame could carry to text that holds
// private link keys, each with its own secret, and gives every list one
// element: secrets[i] is the i-th secret used.
func fillStrings(v reflect.Value, secrets *[]string, depth int) {
	if depth > 8 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if !v.CanSet() {
			return
		}
		n := len(*secrets)
		s1, s2, s3 := fmt.Sprintf("SECRETa%dx", n), fmt.Sprintf("SECRETb%dx", n), fmt.Sprintf("SECRETc%dx", n)
		*secrets = append(*secrets, s1, s2, s3)
		v.SetString("open http://127.0.0.1:4100/?token=" + s1 + " or http://localhost:4100/?x=1&t=" + s2 + " ?t=" + s3)
	case reflect.Pointer:
		if v.IsNil() && v.CanSet() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		if !v.IsNil() {
			fillStrings(v.Elem(), secrets, depth+1)
		}
	case reflect.Struct:
		if v.Type().PkgPath() == "time" {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fillStrings(v.Field(i), secrets, depth+1)
			}
		}
	case reflect.Slice:
		if v.CanSet() && v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := 0; i < v.Len(); i++ {
			fillStrings(v.Index(i), secrets, depth+1)
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fillStrings(v.Index(i), secrets, depth+1)
		}
	}
}

// The frame is redacted once, on the encoded bytes, by a scanner instead
// of the regular expression: every frame body is byte for byte what the
// regular expression made of the same encoding, and no private link key
// put in any string of the Board reaches the browser.
func TestFrameSecretsStillMasked(t *testing.T) {
	var boards []vm.Board
	for _, name := range []string{"running", "ready", "planning", "decision", "paused", "finished", "bare"} {
		b, _ := fixture(name)
		boards = append(boards, b)
	}
	var filled vm.Board
	var secrets []string
	fillStrings(reflect.ValueOf(&filled).Elem(), &secrets, 0)
	boards = append(boards, filled)
	for n, b := range boards {
		f := FromBoard(b)
		f.SettingsActions = &SettingsState{ProjectID: "p?t=SECRETsettings1x", Capabilities: []SettingCapability{{Op: "settings/set", Warning: "see &token=SECRETsettings2x", Token: "tok"}}}
		f.Review = &ReviewInfo{Key: "k"}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		body, err := encodeFrame(f)
		if err != nil {
			t.Fatal(err)
		}
		if want := oracleRedact(raw); string(body) != string(want) {
			t.Fatalf("board %d: the body differs from the regexp's redaction", n)
		}
		if strings.Contains(string(body), "SECRET") {
			i := strings.Index(string(body), "SECRET")
			t.Fatalf("board %d: a private link key reached the frame: …%s…", n, string(body)[max(0, i-80):min(len(body), i+40)])
		}
	}
	if len(secrets) < 300 {
		t.Fatalf("only %d secrets placed: the filler missed the Board's strings", len(secrets))
	}
}
