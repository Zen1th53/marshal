package workerlaunch

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestWorkerSocketRegistration(t *testing.T) {
	t.Setenv("HOME", tmuxshim.SocketDir(t))
	credential, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(credential), 0700); err != nil {
		t.Fatal(err)
	}
	operator := filepath.Join(filepath.Dir(credential), "operator.sock")
	listener, err := net.Listen("unix", operator)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if revoke, err := RegisterWorkerSocket(operator); err == nil {
		revoke()
		t.Fatal("operator endpoint registered")
	}
	path := filepath.Join(tmuxshim.SocketDir(t), "worker.sock")
	listener2, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener2.Close()
	first, err := RegisterWorkerSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	second, err := RegisterWorkerSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second()
	if len(allowedWorkerSockets()) != 1 {
		t.Fatal("duplicate registration changed the allowlist")
	}
	first()
	first()
	if len(allowedWorkerSockets()) != 1 {
		t.Fatal("revocation removed another listener's grant")
	}
	second()
	if len(allowedWorkerSockets()) != 0 {
		t.Fatal("stopped listener remained allowed")
	}
}
