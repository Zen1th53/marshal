package webboard

import (
	"os"
	"regexp"
	"testing"
)

// The Board's Docs link opens the docs index with its trailing slash: the
// site serves /docs without it as an unstyled page whose relative links break.
func TestBoardDocsLinkOpensDocsIndex(t *testing.T) {
	js, err := os.ReadFile("page/app.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`var docsURL = "([^"]*)"`).FindSubmatch(js)
	if m == nil {
		t.Fatal("docsURL not found in page/app.js")
	}
	if got := string(m[1]); got != "https://marshal.blackhat.uz/docs/" {
		t.Fatalf("docsURL = %q, want the docs index with its trailing slash", got)
	}
}
