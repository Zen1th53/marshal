package crash

import "testing"

func TestPlatformIsOneTheServerKnows(t *testing.T) {
	for _, c := range [][4]string{
		{"darwin", "arm64", "darwin", "arm64"},
		{"linux", "amd64", "linux", "amd64"},
		{"windows", "amd64", "windows", "amd64"},
		{"freebsd", "riscv64", "other", "other"},
		{"linux", "386", "linux", "other"},
	} {
		if os, arch := Platform(c[0], c[1]); os != c[2] || arch != c[3] {
			t.Errorf("%s/%s became %s/%s", c[0], c[1], os, arch)
		}
	}
}
