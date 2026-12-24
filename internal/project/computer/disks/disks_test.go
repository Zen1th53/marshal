package disks

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const mounts = `sysfs /sys sysfs rw 0 0
/dev/nvme0n1p2 / ext4 rw 0 0
/dev/nvme0n1p1 /boot/efi vfat rw 0 0
/dev/loop3 /snap/core/1 squashfs ro 0 0
server:/work /mnt/far nfs4 rw 0 0
/dev/sda1 /mnt/big\040disk ext4 rw 0 0
/dev/sda1 /srv/again ext4 rw 0 0
tmpfs /tmp tmpfs rw 0 0
tank/a /tank zfs rw 0 0
tank/b /tank/b zfs rw 0 0
`

func TestDisksOnce(t *testing.T) {
	asked := []string{}
	got := list(fromMounts(mounts), "", "", func(place string) (uint64, uint64, bool) {
		asked = append(asked, place)
		return 100, 10, true
	})
	want := []Disk{{Place: "/", Total: 100, Free: 10, System: true}, {Place: "/mnt/big disk", Total: 100, Free: 10}, {Place: "/tank", Total: 100, Free: 10}}
	if !reflect.DeepEqual(got, want) || len(asked) != 3 {
		t.Errorf("%+v, asked %q", got, asked)
	}
	for path, disk := range map[string]string{"/srv/again/shop": "/dev/sda1", "/srv/against": "/dev/nvme0n1p2", "/mnt/far/shop": "", "/tmp/x": "", "/tank/b/x": "tank"} {
		if v := holding(fromMounts(mounts), path); v.disk != disk {
			t.Errorf("%s: %+v", path, v)
		}
	}
}

// The real disks of this computer.
func TestDisksHere(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCACHE", cache)
	system := 0
	for _, d := range List(t.TempDir()) {
		t.Logf("%+v", d)
		if d.System {
			system++
		}
		if d.Total == 0 || d.Free > d.Total || d.Project != d.GoCache {
			t.Errorf("%+v", d)
		}
	}
	if system != 1 {
		t.Errorf("the system disk is there %d times", system)
	}
}
