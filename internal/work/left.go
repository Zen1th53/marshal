package work

import (
	"os"

	"github.com/Zen1th53/marshal/internal/work/temporary"
)

// ClearLeft removes the temporary folders that this branch made for a Marshal which was
// killed. Those of one that still runs stay. Call it once at the start; it takes a moment
// only. It needs no Connect.
func (h *Head) ClearLeft() { temporary.Clear(os.TempDir()) }
