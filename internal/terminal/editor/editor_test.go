package editor

import "testing"

func TestPasteMatchesVisibleWords(t *testing.T) {
	var text Text
	text.Insert("Oʻzbekcha\r\nЎзбекча\tПривет\x07\x1b\u202e👩🏽‍💻\u202c")
	if got := text.String(); got != "Oʻzbekcha\nЎзбекча\tПривет👩🏽‍💻" {
		t.Fatalf("unexpected message %q", got)
	}
	text.Left()
	if text.Before() != "Oʻzbekcha\nЎзбекча\tПривет" {
		t.Fatal("cursor split the emoji")
	}
	text.Delete()
	if text.String() != text.Before() {
		t.Fatal("emoji partially removed")
	}
}
