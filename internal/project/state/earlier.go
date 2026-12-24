package state

import "github.com/Zen1th53/marshal/internal/project/state/earlier"

// Earlier is a reader of what an earlier Marshal left in a user's folder.
func Earlier(folder string) earlier.Reader { return earlier.Reader{Folder: folder} }
