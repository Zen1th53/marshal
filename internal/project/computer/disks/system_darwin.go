package disks

import (
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

// volumes asks for the list that the system has ready, so that no disk is waited
// for.
func volumes() []volume {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	list := make([]unix.Statfs_t, n+4) // some may come meanwhile
	if n, err = unix.Getfsstat(list, unix.MNT_NOWAIT); err != nil {
		return nil
	}
	var all []volume
	for _, s := range list[:min(n, len(list))] {
		v := volume{place: unix.ByteSliceToString(s.Mntonname[:])}
		// What the system hides from the user is not shown, and an image that can only
		// be read does not fill up. The system's own volume is read-only too.
		shown := s.Flags&unix.MNT_DONTBROWSE == 0 && s.Flags&unix.MNT_RDONLY == 0 || v.place == "/" || v.place == dataVolume
		if s.Flags&unix.MNT_LOCAL != 0 && shown {
			v.disk = device(unix.ByteSliceToString(s.Mntfromname[:]), unix.ByteSliceToString(s.Fstypename[:]))
		}
		all = append(all, v)
	}
	return all
}

// dataVolume holds what the user writes, wherever it seems to lie.
const dataVolume = "/System/Volumes/Data"

var container = regexp.MustCompile(`^/dev/disk[0-9]+`)

// device is the same for all volumes of an APFS container: they share its space.
func device(from, system string) string {
	if !strings.HasPrefix(from, "/dev/") {
		return ""
	}
	if system == "apfs" {
		return container.FindString(from)
	}
	return from
}

func size(place string) (total, free uint64, known bool) {
	var s unix.Statfs_t
	if unix.Statfs(place, &s) != nil || s.Blocks == 0 {
		return 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), true
}
