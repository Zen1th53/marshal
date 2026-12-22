package webboard

import (
	"bytes"
	"html"

	"github.com/Zen1th53/marshal/internal/whatsnew"
)

// Ship the note with the page. The Board frame supplies the running version.
func withReleaseNote(page []byte) []byte {
	return bytes.Replace(page, []byte("<!-- release note -->"), []byte(html.EscapeString(whatsnew.Note)), 1)
}
