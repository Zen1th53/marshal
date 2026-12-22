package measure

import (
	"fmt"
	"os"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

func residentMemory(refs []processgroup.Reference) (uint64, bool) {
	var total uint64
	found := false
	for _, ref := range refs {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", ref.PID))
		if err != nil {
			continue // It ended after it was listed.
		}
		if pages, ok := statmResident(string(data)); ok {
			total, found = total+pages*uint64(os.Getpagesize()), true
		}
	}
	return total, found
}
