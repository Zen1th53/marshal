package opennode

import "fmt"

// signOf tells one folder from every other on this computer: its number on the disk
// and the time it was made. Both stay when it is renamed. The number alone is not
// enough, because some disks give that of a removed folder to a new one. It is empty
// when the system does not know both.
func signOf(folder string) string {
	number, made := numbers(folder)
	if number == 0 || made <= 0 {
		return ""
	}
	return fmt.Sprintf("%x-%x", number, made)
}

// movedHere reports whether p's folder is the one with this sign, and lies no more
// where p was opened the last time.
func movedHere(p Project, sign string) bool {
	return sign != "" && p.Sign == sign && signOf(p.Folder) != sign
}
