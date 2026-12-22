package workerlaunch

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
)

func TestEndpointFollowsHomeOnlyInAnIsolatedRun(t *testing.T) {
	usual := filepath.Join("/tmp", operatorDirName())
	runtimeDir := t.TempDir()
	endpoint := func(home string) string {
		t.Helper()
		t.Setenv("HOME", home)
		if err := ensureOperatorEndpointDir(); err != nil {
			t.Fatal(err)
		}
		if isolatedhome.On() {
			t.Cleanup(func() { _ = os.RemoveAll(isolatedhome.Path("")) })
		}
		path, err := operatorEndpointPath(runtimeDir)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	one, two := t.TempDir(), t.TempDir()

	// A launch with another HOME must find the host that runs in the project.
	t.Setenv(isolatedhome.Variable, "")
	if a, b := endpoint(one), endpoint(two); a != b || filepath.Dir(a) != usual {
		t.Fatalf("usual run: %q and %q, want one file in %q", a, b, usual)
	}

	t.Setenv(isolatedhome.Variable, "1")
	a, b := endpoint(one), endpoint(two)
	if a == b || filepath.Dir(a) == usual || filepath.Dir(b) == usual {
		t.Fatalf("isolated runs share an endpoint: %q and %q", a, b)
	}
	// The workers of an isolated run stay away from the user's own Marshal.
	for _, dir := range []string{usual, filepath.Dir(b)} {
		if denied := operatorSocketFallbackDirectories(); !slices.Contains(denied, canonicalPath(dir)) {
			t.Fatalf("%q is not denied to workers: %v", dir, denied)
		}
	}

	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skipf("this account has no home on record: %v", err)
	}
	t.Setenv("HOME", account.HomeDir)
	if got := stableOperatorDir(); got != usual {
		t.Fatalf("the account's own home gives %q, want %q", got, usual)
	}
}
