package cli

import (
	"encoding/json"
	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/project"
	"net"
	"net/http"
	"path/filepath"

	"strings"
	"testing"
)

func TestOperatorCLIRequiresRunningHost(t *testing.T) {
	root := initProject(t)
	for _, args := range [][]string{
		{"run", "pause", "run"}, {"run", "resume", "run"}, {"run", "stop", "run"},
		{"task", "retry", "task", "--run", "run", "--revision", "1"},
	} {
		_, stderr, code := runCLI(t, root, args...)
		if code == 0 || !strings.Contains(stderr, "start `marshal serve`") {
			t.Fatalf("%v: %d %s", args, code, stderr)
		}
	}
}

func TestOperatorCLIRoutesTypedCommands(t *testing.T) {
	root := initProject(t)
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(layout.RuntimeDir, "operator.sock"))
	if err != nil {
		t.Fatal(err)
	}
	commands := make(chan api.OperatorCommand, 4)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/v1/operator/snapshot":
			data = control.Snapshot{Runs: []control.RunDTO{{ID: "run", SessionID: "session", Revision: 7, Tasks: []control.TaskDTO{{ID: "plan-task", CanonicalID: "canonical-task"}}}}}
		case "/v1/operator/submit":
			var command api.OperatorCommand
			if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			commands <- command
			data = control.Receipt{RequestID: command.RequestID, TargetID: command.TargetID, State: control.Completed}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		encoded, _ := json.Marshal(data)
		_ = json.NewEncoder(w).Encode(api.Envelope{Data: encoded})
	})}
	go server.Serve(listener)
	defer server.Close()
	for _, operation := range []string{"pause", "resume", "stop", "retry"} {
		args := []string{"run", operation, "run", "--request-id", "request-" + operation}
		target := "run:run"
		expected := int64(7)
		kind := "run/" + operation
		if operation == "retry" {
			args = []string{"task", "retry", "plan-task", "--run", "run", "--revision", "3", "--request-id", "request-retry"}
			target, expected, kind = "canonical-task", 3, "task/retry"
		}
		_, stderr, code := runCLI(t, root, args...)
		if code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
		command := <-commands
		if command.Operation != kind || command.TargetID != target || command.ExpectedRevision != expected || command.SessionID != "session" || command.RequestID != "request-"+operation || command.IdempotencyKey != command.RequestID {
			t.Fatalf("incorrect typed request: %+v", command)
		}
	}
}
