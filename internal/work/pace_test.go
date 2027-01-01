package work

import "testing"

func TestNineWorkersByDefault(t *testing.T) {
	h := New()
	h.Connect(Needs{Store: memory()})
	t.Cleanup(h.Close)
	for i := 1; i <= 9; i++ {
		k := kept{Run: Run{ID: newID(), State: Running}}
		if why, err := h.reserve(&k, "engine", h.rules()); err != nil || why != "" {
			t.Fatalf("worker %d: %s %v", i, why, err)
		}
	}
	for _, rules := range []Rules{{AtOnce: 9}, {PerEngine: map[string]int{"engine": 9}}} {
		if why, err := h.reserve(&kept{Run: Run{ID: newID()}}, "engine", rules); err != nil || why == "" {
			t.Fatalf("chosen limit ignored: %q %v", why, err)
		}
	}
}
