//go:build linux || darwin

package process

import (
	"os"
	"slices"
	"testing"
)

// Only processes that were proven to belong to the program are followed.
func TestFamily(t *testing.T) {
	one := func(pid, parent, group int) entry { return entry{identity{pid, "start"}, parent, group} }
	f := newFamily(identity{900001, "start"})
	pids := func() (out []int) {
		for _, e := range f.live {
			out = append(out, e.id.pid)
		}
		slices.Sort(out)
		return out
	}
	check := func(want ...int) {
		t.Helper()
		if got := pids(); !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	other := one(900050, 1, 900050)
	// 3 left the group of the program, 4 is a child of 3.
	f.update([]entry{one(900001, 5, 900001), one(900002, 900001, 900001), one(900003, 900002, 900003), one(900004, 900003, 900003), other})
	check(900001, 900002, 900003, 900004)
	// The program and 2 have ended; 3 has another father; 6 is new in the first group.
	f.update([]entry{one(900003, 1, 900003), one(900004, 900003, 900003), one(900006, 1, 900001), other})
	check(900003, 900004, 900006)
	// The number of 4 now belongs to another program.
	f.update([]entry{one(900003, 1, 900003), {identity{900004, "later"}, 1, 900004}, other})
	check(900003)
	f.update([]entry{other})
	check()
	f.update([]entry{one(900007, 1, 900001)}) // the group's number was given away
	check()
}

func TestTable(t *testing.T) {
	me, alive, err := identify(os.Getpid())
	table, tableErr := processTable()
	if err != nil || tableErr != nil || !alive {
		t.Fatal(alive, err, tableErr)
	}
	if !slices.ContainsFunc(table, func(e entry) bool { return e.id == me && e.parent == os.Getppid() }) {
		t.Error("this process is not in the table")
	}
}
