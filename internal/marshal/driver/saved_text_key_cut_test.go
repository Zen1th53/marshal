package driver

import (
	"bytes"
	"strings"
	"testing"
)

// Plain text is masked in parts of about 64 KB. A private key that lies across
// the place where a part ends is still masked as a whole.
func TestSavedTextMasksAKeyAcrossTheCut(t *testing.T) {
	const line = "SYNTHETICkey0123456789abcdefghijklmnopqrstuvwxyz\n"
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat(line, 8) + "-----END RSA PRIVATE KEY-----\n"
	for _, before := range []int{1, 100, len(key) / 2, len(key) - 40} { // bytes of the key before the cut
		var to bytes.Buffer
		s := newSavedText(&to)
		text := strings.Repeat("ordinary words\n", (savedTextMax-before-1)/15)
		text += strings.Repeat("y", savedTextMax-before-len(text)-1) + "\n"
		_, _ = s.Write([]byte(text + key + "after\n"))
		s.end()
		if n := strings.Count(to.String(), "SYNTHETICkey"); n > 0 {
			t.Errorf("%d bytes of the key before the cut: %d of its 8 lines are saved", before, n)
		}
		if !strings.HasPrefix(to.String(), text) || !strings.HasSuffix(to.String(), "after\n") {
			t.Errorf("%d bytes of the key before the cut: the text around it is lost", before)
		}
	}
}

// Other shapes of a key that two or three parts share, and words that only name
// one: every way of cutting saves the same as no cut at all.
func TestMaskSavedPartsLikeTheWhole(t *testing.T) {
	line := strings.Repeat("SYNTHETICkey/+90", 4) + "\n"
	for name, text := range map[string]string{
		"a short last line": "before\n-----BEGIN PRIVATE KEY-----\n" + strings.Repeat(line, 4) + "c2hvcnQ=\n-----END PRIVATE KEY-----\nafter, it goes on.\n",
		"with headers":      "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,00\n\n" + strings.Repeat(line, 4) + "-----END RSA PRIVATE KEY-----\nafter.\n",
		"only its name":     "It begins with -----BEGIN PRIVATE KEY-----\nand then come lines of letters\nand digits. That is all.\n",
		"two keys":          strings.Repeat("-----BEGIN PRIVATE KEY-----\n"+strings.Repeat(line, 2)+"-----END PRIVATE KEY-----\n", 2),
	} {
		whole, _ := maskSavedPart(text, false)
		lines := strings.SplitAfter(text, "\n")
		for cut := range lines {
			for next := cut; next < len(lines); next++ {
				var got string
				inKey := false
				for _, part := range [][]string{lines[:cut], lines[cut:next], lines[next:]} {
					if len(part) == 0 {
						continue
					}
					var masked string
					masked, inKey = maskSavedPart(strings.Join(part, ""), inKey)
					got += masked
				}
				if strings.Contains(got, "SYNTHETICkey") {
					t.Errorf("%s, cut at %d and %d: a line of the key is saved: %q", name, cut, next, got)
				}
				if name == "only its name" && got != whole {
					t.Errorf("%s, cut at %d and %d: %q, whole %q", name, cut, next, got, whole)
				}
			}
		}
	}
}
