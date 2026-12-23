package settingscatalog

import "github.com/Zen1th53/marshal/internal/marshal"

// The tests of Auto run with it open; the tests of the lock close it again.
func init() { marshal.SetAutoOpenForTests(true) }
