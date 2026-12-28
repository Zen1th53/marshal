package marshal

import (
	"strings"
	"testing"
)

// The second of two connected branches is accepted after the first, and Marshal makes its connection
// again. The notice, the page and the terminal say so, and that Accept is needed once more.
func TestAConnectionMadeAgainIsTold(t *testing.T) {
	w := bothOrdered(t, writes("main.js", shopLine+counterLines+refundsLines)+"  wait: 200ms\n"+writes("node.json", bothChildren)+"  say: The start calls the refunds now.\n")
	for _, title := range []string{"counter", "Give refunds"} {
		w.connect(title)
		w.isConnected(title)
	}
	if why := w.accept(w.run("the first", "counter", connected)); why != "" {
		t.Fatal(why)
	}
	if why := w.accept(w.run("the second", "Give refunds", connected)); !strings.Contains(why, "Marshal started to make the connection again") {
		t.Fatalf("not connected again: %q", why)
	}
	w.p.until("the end of the new connection", func(f frame) bool {
		return strings.Contains(f.raw, "The branch of “Give refunds” is connected.") || strings.Contains(f.raw, "The branch of “Give refunds” was connected again")
	})
	k := w.isConnected("Give refunds")
	if news := w.r.before.textOf("run/" + k.ID); !strings.Contains(news, "was connected again, because main had changed. Nothing of it is merged yet") {
		t.Errorf("the notice is %q", news)
	}
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, "Marshal made the connection again. Your Accept has merged nothing yet.") {
			t.Errorf("the card in the %s says %q", window, why)
		}
	}
	if why := w.accept(k); why != "" || !strings.Contains(w.read("main.js"), refundsLines) {
		t.Errorf("not merged: %q", why)
	}
	lines, err := w.r.needsOfWeb().Logs.LastLines(50)
	if err != nil {
		t.Fatal(err)
	}
	said := ""
	for _, l := range lines {
		said += l.Text + "\n"
	}
	if !strings.Contains(said, "Accept of “Give refunds” has to wait: The connection no longer fits.") || strings.Contains(said, "failed") {
		t.Errorf("Logs say %s", said)
	}
}
