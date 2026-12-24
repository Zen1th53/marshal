package webboard

import (
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/store"
)

// Every operation the page can offer for the team is one the journal takes.
// Without that a press is refused before it reaches the Marshal.
func TestTheJournalTakesEveryTeamOperation(t *testing.T) {
	st := freshSettingsStore(t)
	for i, op := range TeamOps {
		_, err := st.AdmitWebSetting(t.Context(), store.WebIntent{ProjectID: "project", Owner: "owner", Session: "s", RequestID: fmt.Sprintf("00112233445566778899aabbccdd%04d", i),
			Digest: op, Op: op, Key: op, TargetKind: "team"})
		if err != nil {
			t.Errorf("%s: %v", op, err)
		}
	}
}
