package pace

import "fmt"

// Full says in one sentence why a worker of an engine has to wait, or nothing.
// running are the engines of the workers that run. A most of 0 means no limit;
// each has the limits of single engines, and an engine that is not in it has none.
func Full(running []string, engine string, most int, each map[string]int) string {
	if most > 0 && len(running) >= most {
		return fmt.Sprintf("Waits for a free place: %s, and you let no more run at once.", count(len(running)))
	}
	limit, same := each[engine], 0
	for _, e := range running {
		if e == engine {
			same++
		}
	}
	if limit > 0 && same >= limit {
		return fmt.Sprintf("Waits for a free place: %s with this engine, and you let no more of them run at once.", count(same))
	}
	return ""
}

func count(n int) string {
	if n == 1 {
		return "1 worker runs"
	}
	return fmt.Sprintf("%d workers run", n)
}

// Usual is how many workers a computer with so many processors carries: half of
// them, at least 1 and at most 8, because every worker also builds and tests.
func Usual(processors int) int { return min(8, max(1, processors/2)) }
