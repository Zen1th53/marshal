package marshal

import "testing"

func lookThrough(t *testing.T) *glass { t.Skip("Windows has no terminal window"); return nil }
