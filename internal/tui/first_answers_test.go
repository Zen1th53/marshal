package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

// The answers of a waiting card are words for the entry that opens it.
func TestPaletteFindsTheCardByItsAnswer(t *testing.T) {
	cp := NewCommandPalette(NewTheme(ThemeNoColor, false, false), boardPaletteActions(nil))
	for query, id := range map[string]string{"deliver": "home.decide", "accept": "architecture.browse"} {
		cp.query = []rune(query)
		cp.filter()
		found := false
		for _, a := range cp.filtered {
			found = found || a.ID == id
		}
		if !found {
			t.Errorf("%q does not find %s", query, id)
		}
	}
}

func TestImportedMemoriesSayWhenTheCountIsOpen(t *testing.T) {
	if d := importedMemoriesDecision(3, false); d.card.Title != "3 imported memories to review" {
		t.Error(d.card.Title)
	}
	if d := importedMemoriesDecision(9990, true); !strings.HasPrefix(d.card.Title, "At least ") {
		t.Error(d.card.Title)
	}
}

func TestPersonalSettingUsageHasItsHelp(t *testing.T) {
	if usage, ok := userSettingUsage("crash-reports"); !ok || !strings.Contains(usage, "user") || strings.HasSuffix(usage, " · ") || strings.Count(usage, " · ") < 3 {
		t.Errorf("usage: %q", usage)
	}
}

func TestOnlyALimitIsNamedAsOne(t *testing.T) {
	if !app.NamesProviderLimit("You've hit your usage limit. It resets at 3pm.") || app.NamesProviderLimit("connection reset by peer") {
		t.Error("the limit of an account is not told from another failure")
	}
}
