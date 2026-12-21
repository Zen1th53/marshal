package redaction

import (
	"strings"
	"testing"
)

func TestBoardLinkRedactsWrappedAndPartialTokens(t *testing.T) {
	const prefix = "http://127.0.0.1:12345/?t="
	token := strings.Repeat("X", 43)
	for i := 0; i < len(token); i++ {
		for _, value := range []string{token[:i], token[:i] + "\r\n  " + token[i:], token[:i/2] + "\n" + token[i/2:i]} {
			for _, redact := range []func(string) string{RedactBoardLinks, RedactAll, Private} {
				if strings.Contains(redact(prefix+value+"#architecture"), "X") {
					t.Fatalf("token fragment at split %d", i)
				}
			}
		}
	}
}

func TestBoardLinkEveryWrap(t *testing.T) {
	link := "http://127.0.0.1:12345/?t=" + strings.Repeat("X", 43)
	for i := 0; i <= len(link); i++ {
		for _, wrap := range []string{"\n", " │\r\n│  ", " ║\n║ ", " |\n| ", " \x1b[0m│\n│\x1b[32m "} {
			for _, redact := range []func(string) string{RedactBoardLinks, Private, RedactAll} {
				if strings.Contains(redact(link[:i]+wrap+link[i:]+"#architecture"), "X") {
					t.Fatalf("leak at %d with %q", i, wrap)
				}
			}
		}
	}
}
