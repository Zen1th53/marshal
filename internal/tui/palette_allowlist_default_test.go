//go:build governed

package tui

import "testing"

const paletteGoldenName = "palette-governed"

// The governed edition's palette keeps the capability registry after the
// Board's keys, without the rows the Board already lists by their key, and
// can quit.
func TestGovernedPaletteKeepsRegistry(t *testing.T) {
	rows := map[string]int{}
	commands := map[string]int{}
	for _, a := range append(boardPaletteActions(nil), paletteRegistryActions()...) {
		rows[a.ID]++
		commands[a.Command]++
	}
	for _, id := range []string{"workers.stop", "run.resume", "home.quit", "claim.inspect", "provider.status", "team.list", "doctor.run", "fkey.update"} {
		if rows[id] != 1 {
			t.Errorf("the governed palette needs exactly one %s", id)
		}
	}
	if rows["goal.pause"] != 0 {
		t.Error("obsolete goal.pause is still offered")
	}
	for _, command := range []string{"/update", "/doctor"} {
		if commands[command] != 1 {
			t.Errorf("governed palette has %d rows for %s, want one", commands[command], command)
		}
	}
}
