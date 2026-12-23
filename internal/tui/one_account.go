package tui

import (
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
)

// An account is named only where there are several of one provider. Somebody
// with one account reads the engine's name and nothing about folders.

// severalAccounts reports whether quotas has more than one account of provider.
func severalAccounts(quotas []usage.Quota, provider string) bool {
	n := 0
	for _, q := range quotas {
		if q.Provider == provider {
			n++
		}
	}
	return n > 1
}

// nameOnlySeveral takes the account's name off each provider that has one.
func nameOnlySeveral(limits []vm.ProviderLimits) {
	count := map[string]int{}
	for _, l := range limits {
		count[l.Provider]++
	}
	for i := range limits {
		if l := &limits[i]; count[l.Provider] == 1 {
			l.Label, l.OnlyAccount = "", true
		}
	}
}

// limitsAccount is how the Board names the account of l.
func limitsAccount(l vm.ProviderLimits) string {
	if l.OnlyAccount {
		return ""
	}
	return firstSet(l.Label, l.Account)
}

// otherAccounts are the accounts of q's provider besides q itself.
func otherAccounts(accounts []usage.Quota, q usage.Quota) []usage.Quota {
	var out []usage.Quota
	for _, a := range accounts {
		if a.Provider == q.Provider && a.Account != q.Account {
			out = append(out, a)
		}
	}
	return out
}
