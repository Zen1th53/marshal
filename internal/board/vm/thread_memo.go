package vm

import "github.com/Zen1th53/marshal/internal/memo"

// A conversation is projected again for every few words that arrive, and
// masking is by far the most expensive part of it. The texts that did not
// change come from here.
var threadMasked = memo.New[threadShown](16 << 20)

type threadShown struct {
	texts     []string
	truncated bool
}

// remember returns what mask makes of the input. It must depend on nothing else
// and touch nothing but the Truncated of its argument.
func remember(out *Thread, input []string, mask func(*Thread) []string) []string {
	key := memo.Of(input...)
	shown, ok := threadMasked.Get(key)
	if !ok {
		var own Thread
		shown.texts = mask(&own)
		shown.truncated = own.Truncated
		size := 0
		for _, s := range shown.texts {
			size += len(s)
		}
		threadMasked.Put(key, shown, size)
	}
	out.Truncated = out.Truncated || shown.truncated
	return shown.texts
}
