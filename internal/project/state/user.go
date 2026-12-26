package state

import usernode "github.com/Zen1th53/marshal/internal/project/state/user"

// OfUser is the store of the user's own records. kept is the folder where
// Marshal keeps everything.
func OfUser(kept string) Store { return Store{Dir: usernode.Records(kept)} }
