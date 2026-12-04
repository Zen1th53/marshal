//go:build darwin

package workerlaunch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A confined worker must reach the system DNS resolver, or every provider
// fails with ENOTFOUND before it can call its API.
func TestWorkerCanReachDarwinResolver(t *testing.T) {
	if _, err := os.Stat(darwinResolverSocket); err != nil {
		t.Skipf("resolver socket unavailable: %v", err)
	}
	path := filepath.Join(credentialDirectory(t), "credential")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", `import socket,sys
s=socket.socket(socket.AF_UNIX)
s.settimeout(5)
s.connect(sys.argv[1])
s.close()`, darwinResolverSocket)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
	if err := prepare(cmd, path); err != nil {
		t.Fatal(err)
	}
	profile := cmd.Args[2]
	quotedResolver := strconv.Quote(darwinResolverSocket)
	for _, required := range []string{
		`(allow network-outbound (literal ` + quotedResolver + `))`,
		`(deny file-write* (literal ` + quotedResolver + `))`,
		`(deny file-write-unlink (literal "/private/var/run"))`,
	} {
		if !strings.Contains(profile, required) {
			t.Fatalf("Darwin profile missing resolver boundary %q", required)
		}
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("confined worker cannot reach the DNS resolver: %v: %s", err, output)
	}
}
