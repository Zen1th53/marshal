package constitution

import "strings"

// ownerWords are the sentences inside the private protocols that Marshal is
// told to say to the owner. On their own they are ordinary messages; only the
// instructions around them are private.
var ownerWords = []string{
	"The architecture is ready. Press w on the Board to open the Web Board, then select Accept under Architecture.",
	"card under From you on the Board.",
	"Done: 4 tasks verified and merged. go test ./... passed. Not done: nothing.",
	"On the terminal Board, press Ctrl+X twice or type /stop for Stop.",
	"Board's Ctrl+K, then decide entry",
}

// How far an excerpt must run past the owner's words to be an instruction.
const ownerWordsPast = 12

// ProtocolExcerpts returns, for each line of a private protocol of at least
// size bytes, the beginning that identifies it: prefix bytes, or more when
// those are only words for the owner. Whitespace is collapsed, so compare
// with collapsed text. A line made wholly of such words identifies nothing.
func ProtocolExcerpts(text string, size, prefix int) []string {
	var out []string
	eachProtocolLine(text, func(_, line string, spoken func(int) int) {
		if len(line) < size {
			return
		}
		n := min(prefix, len(line))
		if end := spoken(n); end > 0 {
			if n = end + ownerWordsPast; n > len(line) {
				if end >= len(line) {
					return
				}
				n = len(line)
			}
		}
		out = append(out, line[:n])
	})
	return out
}

// eachProtocolLine visits the lines with their collapsed form. spoken(n)
// tells where the owner's words covering the first n bytes of the line end,
// counted from its beginning, or 0 when they do not cover them.
func eachProtocolLine(text string, visit func(raw, line string, spoken func(int) int)) {
	flat := strings.Join(strings.Fields(text), " ")
	var spans [][2]int
	for _, words := range ownerWords {
		for from := 0; ; {
			i := strings.Index(flat[from:], words)
			if i < 0 {
				break
			}
			spans = append(spans, [2]int{from + i, from + i + len(words)})
			from += i + len(words)
		}
	}
	at := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.Join(strings.Fields(raw), " ")
		if line == "" {
			continue
		}
		start := at
		at += len(line) + 1
		visit(raw, line, func(n int) int {
			for _, s := range spans {
				if s[0] <= start && start+n <= s[1] {
					return s[1] - start
				}
			}
			return 0
		})
	}
}
