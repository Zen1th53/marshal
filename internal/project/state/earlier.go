package state

import "github.com/Zen1th53/marshal/internal/project/state/earlier"

// Earlier is a reader of what an earlier Marshal left in a user's folder.
func Earlier(folder string) earlier.Reader { return earlier.Reader{Folder: folder} }

// EarlierUser is what the user had chosen for every project in an earlier Marshal.
func EarlierUser() (earlier.Chosen, error) { return earlier.ReadUser() }
