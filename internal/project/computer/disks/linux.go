package disks

import (
	"slices"
	"strconv"
	"strings"
)

// notDisks are file systems on a device that is no place to write to.
var notDisks = []string{"squashfs", "iso9660", "udf", "erofs"}

// fromMounts reads Linux's own list. It is built everywhere, so that it can be
// tried everywhere.
func fromMounts(text string) []volume {
	var all []volume
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		v := volume{place: plain(f[1])}
		small := v.place == "/boot" || strings.HasPrefix(v.place, "/boot/") || v.place == "/efi"
		switch {
		case slices.Contains(notDisks, f[2]) || small:
		case strings.HasPrefix(f[0], "/dev/"):
			v.disk = f[0]
		case f[2] == "zfs":
			v.disk, _, _ = strings.Cut(f[0], "/") // the pool
		case v.place == "/" && f[2] == "overlay": // inside a container
			v.disk = "/"
		}
		all = append(all, v)
	}
	return all
}

// plain brings back the signs that the list writes as numbers, such as \040.
func plain(place string) string {
	var out strings.Builder
	for i := 0; i < len(place); i++ {
		if place[i] == '\\' && i+3 < len(place) {
			if n, err := strconv.ParseUint(place[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		out.WriteByte(place[i])
	}
	return out.String()
}
