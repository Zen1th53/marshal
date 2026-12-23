package redaction

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Leaving patterns out by their words must not change a single result. The
// samples are every string literal of this package's tests, which hold each
// form of secret the package knows, also in other letter cases.
func TestWordScanChangesNoResult(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	literal := regexp.MustCompile("\"(?:[^\"\\\\\\n]|\\\\.)*\"|`[^`]*`")
	samples, masked := 0, 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, quoted := range literal.FindAllString(string(data), -1) {
			text, err := strconv.Unquote(quoted)
			if err != nil {
				continue
			}
			for _, sample := range []string{text, strings.ToUpper(text), strings.ToLower(text), "x\n" + text + " " + text, strings.NewReplacer("s", "\u017f", "k", "\u212a").Replace(text)} {
				want := redactAll(sample, &wordScan{always: true})
				if got := RedactAll(sample); got != want {
					t.Fatalf("%q\n got %q\nwant %q", sample, got, want)
				}
				samples++
				if want != sample {
					masked++
				}
			}
		}
	}
	if samples < 500 || masked < 100 {
		t.Fatalf("only %d samples, %d with a secret; the test proves nothing", samples, masked)
	}
}
