package awake

import "testing"

func TestKeeper(t *testing.T) {
	on, starts := false, 0
	k := Keeper{Start: func() func() { on = true; starts++; return func() { on = false } }}
	k.Works("a", true)
	k.Works("b", true)
	k.Works("a", false)
	k.Works("a", false)
	if !on || starts != 1 {
		t.Errorf("%v %d", on, starts)
	}
	k.Works("b", false)
	if on {
		t.Error("it stays awake for nobody")
	}
	(&Keeper{}).Works("a", true)
}
