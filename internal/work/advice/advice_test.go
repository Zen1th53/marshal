package advice

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAdvice(t *testing.T) {
	var all []Past
	add := func(n int, p Past) {
		for range n {
			all = append(all, p)
		}
	}
	add(4, Past{Engine: "a", Name: "A", Took: 21 * time.Minute, Whole: true, Decided: true, Good: true})
	if n, why := Limit(all, 60); n != 0 || !strings.Contains(why, "it takes 5") {
		t.Errorf("%d %s", n, why)
	}
	add(1, Past{Engine: "a", Name: "A", Took: 90 * time.Minute}) // was stopped, so nobody knows
	add(1, Past{Engine: "a", Name: "A", Took: time.Minute, Whole: true, Decided: true})
	if n, why := Limit(all, 60); n != 35 || !strings.Contains(why, "21 minutes") || !strings.Contains(why, "after 60 minutes") {
		t.Errorf("%d %s", n, why)
	}
	if n, _ := Limit(append(slices.Clone(all), Past{CutAt: 30}), 30); n != 60 {
		t.Errorf("%d", n)
	}
	if e, _ := Engine(all); e != "" {
		t.Error("one engine is no comparison")
	}
	add(5, Past{Engine: "b", Name: "B", Decided: true})
	if e, why := Engine(all); e != "a" || !strings.Contains(why, "A was accepted at the first try 4 times out of 5") {
		t.Errorf("%s %s", e, why)
	}
	add(4, Past{Engine: "b", Name: "B", Decided: true, Good: true})
	add(16, Past{Engine: "b", Name: "B", Decided: true, Good: true})
	if e, why := Engine(all); e != "" || !strings.HasPrefix(why, "No engine") {
		t.Errorf("%s %s", e, why)
	}
}
