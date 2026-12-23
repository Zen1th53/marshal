package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// A worker never starts on a task while the owner's own conversation is open on
// it, and the conversation never opens while a worker starts there.
func TestWorkerAndOwnerNeverShareATask(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	service := h.runtime.Marshal()
	taken, other := marshal.Task{PlanTaskID: "one"}, marshal.Task{PlanTaskID: "two"}
	open := func() (*HostSession, error) {
		driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
		return h.Sessions().Open(t.Context(), HostSessionStart{ID: "own", Provider: "claude", Driver: driver.factory(), Again: true,
			Work: taskFolder{RunID: "run", TaskID: "one"}})
	}
	release, err := service.claimTask("run", taken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := open(); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("it opened beside a worker that starts: %v", err)
	}
	release()
	if _, err := open(); err != nil {
		t.Fatal(err)
	}
	var refused *DispatchAdmissionError
	if _, err := service.claimTask("run", taken); !errors.As(err, &refused) || refused.Admission.Code != AdmissionOwnerConversation ||
		!strings.Contains(err.Error(), "finish or close your conversation with Claude") {
		t.Fatalf("a worker was admitted beside the owner: %v", err)
	}
	if err := service.OwnerConversationIn("run", marshal.Run{Tasks: []marshal.Task{other, taken}}); err == nil {
		t.Fatal("Continue would start the task")
	}
	if err := service.OwnerConversationOn("run", other); err != nil {
		t.Fatalf("another task was held: %v", err)
	}
	if err := h.Sessions().note(t.Context(), HostConversation{ID: "own", Provider: "claude", Role: HostRoleSession, Generation: 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.operation("own", control.EndSession{}); err != nil {
		t.Fatal(err)
	}
	if err := service.OwnerConversationOn("run", taken); err != nil {
		t.Fatalf("the conversation has ended: %v", err)
	}
}

// Neither dropping a task nor the clean-up after a delivery takes the folder away
// under the owner's own conversation.
func TestOwnersFolderIsNotRemovedUnderHim(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	service := h.runtime.Marshal()
	folder := t.TempDir()
	driver := newHostChatDriver(chattransport.Capabilities{Resume: true})
	if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "own", Provider: "claude", Driver: driver.factory(), Again: true,
		Work: taskFolder{RunID: "run", TaskID: "one", Folders: []string{folder}}}); err != nil {
		t.Fatal(err)
	}
	run := marshal.Run{State: marshal.Merging, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.HandedIn}, {PlanTaskID: "two", State: marshal.Queued}}}
	run.Settings.WorkMode = marshal.WorkModeManual
	var refused *DispatchAdmissionError
	if _, err := service.dropOwnerTask(t.Context(), "run", run, 1, "one", "owner", false); !errors.As(err, &refused) || refused.Admission.Code != AdmissionOwnerConversation {
		t.Fatalf("drop = %v", err)
	}
	if run.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("the refused drop changed the task to %s", run.Tasks[0].State)
	}
	if _, err := service.closeUnbuiltManualRun(t.Context(), "run", run, 1, "owner"); !errors.As(err, &refused) {
		t.Fatalf("closing the unbuilt run = %v", err)
	}
	if _, err := h.Sessions().claimFolder(folder); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("clean-up = %v", err)
	}
	release, err := h.Sessions().claimFolder(t.TempDir())
	if err != nil {
		t.Fatalf("another folder was held: %v", err)
	}
	release()
}
