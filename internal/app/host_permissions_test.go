package app

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/permission"
)

func TestHostPendingPermissionsSurviveClientReplacement(t *testing.T) {
	runtime := architectureServerRuntime(t)
	host, err := NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	req := permission.Request{Kind: "read", Object: runtime.ProjectRoot(), Who: "local request"}
	if err = host.QueuePermission(req); err != nil {
		t.Fatal(err)
	}
	if err = host.QueuePermission(req); err != nil {
		t.Fatal(err)
	}
	first := host.PendingPermissions()
	if len(first) != 1 || first[0] != req {
		t.Fatalf("request binding changed: %+v", first)
	}
	first[0].Object = "changed-client-copy"
	replacement := host.PendingPermissions()
	if len(replacement) != 1 || replacement[0] != req {
		t.Fatalf("client altered pending authority: %+v", replacement)
	}
	host.ResolvePermission(req.Key())
	if len(host.PendingPermissions()) != 0 {
		t.Fatal("resolved request remained pending")
	}
	if err = host.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = host.QueuePermission(req); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("shutdown admitted permission: %v", err)
	}
}
