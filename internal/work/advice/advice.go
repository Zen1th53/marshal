package advice

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// Past is one worker that has ended.
type Past struct {
	Engine, Name string        // Name is for the screen
	Took         time.Duration // how long its engine worked; 0 when not known
	CutAt        int           // ended after so many minutes, because the user let it work no longer; else 0
	Whole        bool          // it came to its end by itself, so Took is the whole time

	Decided bool // it says something about the engine: accepted, declined, failed or sent back
	Good    bool // accepted at the first try
}

// Fewest is how many workers there have to be before they say anything.
const Fewest = 5

// Limit suggests how many minutes a worker should be let work. now is the present limit,
// 0 for none. minutes is 0 when there is nothing to suggest; why always says why.
func Limit(all []Past, now int) (minutes int, why string) {
	longest, whole, cut := time.Duration(0), 0, 0
	for _, p := range all {
		switch {
		case p.CutAt > 0:
			cut = max(cut, p.CutAt)
		case p.Whole && p.Took > 0:
			whole++
			longest = max(longest, p.Took)
		}
	}
	if whole < Fewest {
		return 0, fmt.Sprintf("There is no advice on the time yet: %d of your workers came to their end with a known time, and it takes %d.", whole, Fewest)
	}
	took := int(math.Ceil(longest.Minutes()))
	minutes = max(10, roundUp(took+took/2))
	why = fmt.Sprintf("The longest of your last %d workers took %s, so %d minutes leave room for one that takes longer.", whole, count(took), minutes)
	if cut > 0 && cut*2 > minutes { // nobody knows how long that one would have taken
		minutes = roundUp(cut * 2)
		why = fmt.Sprintf("One of your workers was ended after %s before it was done, so its time was too short; %d minutes give twice as much.", count(cut), minutes)
	}
	if now > 0 {
		return minutes, why + fmt.Sprintf(" Now a worker is ended after %s.", count(now))
	}
	return minutes, why + " Now no worker is ended for its time."
}

func roundUp(n int) int { return (n + 4) / 5 * 5 }

func count(minutes int) string {
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// clear is how much better, in parts of 100, an engine has to be to be named.
const clear = 20

// Engine suggests the engine whose work was accepted at the first try clearly more often
// than that of every other. engine is empty when there is nothing to suggest.
func Engine(all []Past) (engine, why string) {
	type score struct {
		engine, name string
		good, all    int
	}
	var scores []score
	for _, p := range all {
		if !p.Decided {
			continue
		}
		at := slices.IndexFunc(scores, func(s score) bool { return s.engine == p.Engine })
		if at < 0 {
			at = len(scores)
			scores = append(scores, score{engine: p.Engine, name: p.Name})
		}
		scores[at].all++
		if p.Good {
			scores[at].good++
		}
	}
	scores = slices.DeleteFunc(scores, func(s score) bool { return s.all < Fewest })
	if len(scores) < 2 {
		return "", fmt.Sprintf("There is no advice on the engine yet: it takes %d workers each of two engines whose work you have decided on.", Fewest)
	}
	share := func(s score) int { return s.good * 100 / s.all }
	slices.SortStableFunc(scores, func(a, b score) int { return share(b) - share(a) })
	first, next := scores[0], scores[1]
	figures := fmt.Sprintf("work of %s was accepted at the first try %d times out of %d, that of %s %d times out of %d", first.name, first.good, first.all, next.name, next.good, next.all)
	if share(first)-share(next) < clear {
		return "", "No engine was clearly better: " + figures + "."
	}
	return first.engine, "Among your last workers, " + figures + ". Their tasks differed, so take it as a hint."
}
