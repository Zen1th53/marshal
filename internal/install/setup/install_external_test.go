//go:build external && unix

package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// playedCurl stands in for curl: it makes the release itself and reaches no
// network. BAD=1 gives a wrong checksum.
const playedCurl = `#!/bin/sh
out=""; address=""
while [ $# -gt 0 ]; do
    case "$1" in
        -o) out="$2"; shift ;;
        https://*) address="$1" ;;
    esac
    shift
done
case "$address" in
    */releases/latest) echo '{"tag_name": "v2.0.0"}' ;;
    *.tar.gz)
        printf 'the new program' >"$PLAY/marshal"
        tar -czf "$out" -C "$PLAY" marshal
        cp "$out" "$PLAY/${address##*/}" ;;
    */checksums.txt)
        cd "$PLAY"
        if command -v sha256sum >/dev/null 2>&1; then sha256sum *.tar.gz >"$out"; else shasum -a 256 *.tar.gz >"$out"; fi
        if [ -n "${BAD:-}" ]; then sed 's/^......../00000000/' "$out" >"$out.2"; mv "$out.2" "$out"; fi ;;
    *) exit 22 ;;
esac
`

func TestInstallScript(t *testing.T) {
	for _, bad := range []string{"", "1"} {
		tools, play, home := t.TempDir(), t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(tools, "curl"), []byte(playedCurl), 0o755); err != nil {
			t.Fatal(err)
		}
		run := exec.Command("sh", "install.sh")
		run.Env = []string{"PATH=" + tools + ":" + os.Getenv("PATH"), "HOME=" + home, "PLAY=" + play, "BAD=" + bad}
		out, err := run.CombinedOutput()
		t.Logf("%s", out)
		got, _ := os.ReadFile(filepath.Join(home, ".local/bin/marshal"))
		if bad == "" && (err != nil || string(got) != "the new program" || !strings.Contains(string(out), "not on your PATH")) {
			t.Errorf("error %v, installed %q", err, got)
		}
		if bad != "" && (err == nil || len(got) != 0) {
			t.Errorf("a wrong checksum: error %v, installed %q", err, got)
		}
	}
}
