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
