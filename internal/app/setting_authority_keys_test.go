package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// The owner-decided settings the store lets the Marshal carry out are exactly
// those a proposal may name, because only a proposal has the owner confirm a
// loosening. Every other owner-decided setting is refused.
func TestStoreAuthorityMatchesProposalKeys(t *testing.T) {
	proposable := map[string]bool{}
	for _, key := range proposalmcp.SettingKeys {
		proposable[key] = true
		if err := store.CheckSettingAuthority("Marshal", key); err != nil {
			t.Errorf("a proposal may name %s, the store refuses it: %v", key, err)
		}
	}
	for _, r := range settingscatalog.Registry() {
		if r.Policy.Decider != settingscatalog.DeciderOwner || proposable[r.Key] {
			continue
		}
		if proposalmcp.ValidSettingProposal(r.Key, "1") {
			t.Errorf("a proposal may name %s", r.Key)
		}
		if store.CheckSettingAuthority("Marshal", r.Key) == nil {
			t.Errorf("%s is the owner's and no proposal may name it, yet the store allows it", r.Key)
		}
	}
}
