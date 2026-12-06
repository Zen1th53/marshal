package store

import (
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// TestAdmitWebSettingAcceptsMemoryOps admits the four owner memory ops at
// capability revision 0 (the record's own revision and digest are checked by
// the memory command), and refuses a second queued claim on the same record
// and op.
func TestAdmitWebSettingAcceptsMemoryOps(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	ids := []string{"00112233445566778899aabbccddeef0", "00112233445566778899aabbccddeef1", "00112233445566778899aabbccddeef2", "00112233445566778899aabbccddeef3"}
	for n, op := range []string{"memory/confirm", "memory/edit", "memory/reject", "memory/tombstone"} {
		i := WebIntent{ProjectID: "p", Owner: "owner", Session: "session", RequestID: ids[n], Digest: "memory-" + op, TargetKind: "memory", Op: op, Key: "MEM-0011", Value: `{"key":"MEM-0011"}`, Revision: 0}
		r, err := st.AdmitWebSetting(t.Context(), i)
		if err != nil || r.Status != "queued" {
			t.Fatalf("%s: %+v %v", op, r, err)
		}
		if err := st.StartWebRequest(t.Context(), i, i.Key); err != nil {
			t.Fatalf("%s: start: %v", op, err)
		}
		if err := st.FinishWebRequest(t.Context(), i, WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Result: "Confirmed MEM-0011 as owner memory."}); err != nil {
			t.Fatalf("%s: finish: %v", op, err)
		}
		got, err := st.WebReceipt(t.Context(), "p", "owner", i.RequestID, i.Digest)
		if err != nil || got.Status != "applied" || got.Result == "" {
			t.Fatalf("%s: receipt %+v %v", op, got, err)
		}
	}
	queued := WebIntent{ProjectID: "p", Owner: "owner", Session: "session", RequestID: "00112233445566778899aabbccddeef4", Digest: "a", TargetKind: "memory", Op: "memory/confirm", Key: "MEM-0022"}
	if _, err := st.AdmitWebSetting(t.Context(), queued); err != nil {
		t.Fatal(err)
	}
	twin := queued
	twin.RequestID, twin.Digest = "00112233445566778899aabbccddeef5", "b"
	if _, err := st.AdmitWebSetting(t.Context(), twin); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("second queued confirm of one record admitted: %v", err)
	}
}
