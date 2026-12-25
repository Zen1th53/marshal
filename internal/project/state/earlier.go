package state

import (
	"os"

	"github.com/Zen1th53/marshal/internal/project/state/earlier"
)

// Earlier is a reader of what an earlier Marshal left in a user's folder.
func Earlier(folder string) earlier.Reader { return earlier.Reader{Folder: folder} }

// ClearEarlier removes what a reader that was killed left among the system's temporary
// files.
func ClearEarlier() { earlier.Clear(os.TempDir()) }

// EarlierTexts keeps what a search in the earlier conversations has read.
type EarlierTexts = earlier.Texts

// EarlierUser is what the user had chosen for every project in an earlier Marshal.
func EarlierUser() (earlier.Chosen, error) { return earlier.ReadUser() }

// EarlierHeat is what the user had chosen there about a hot computer.
func EarlierHeat() (earlier.Heat, error) { return earlier.ReadHeat() }
