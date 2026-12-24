//go:build external

package install

import (
	"os"
	"os/exec"
	"testing"
)

// The test program starts itself again and lets that one end in a real panic.
func TestRealCrash(t *testing.T) {
	if folder := os.Getenv("MARSHAL_TEST_CRASH_IN"); folder != "" {
		h := New()
		h.Connect(Needs{Folder: folder})
		if _, err := h.WatchCrashes(); err != nil {
			t.Fatal(err)
		}
		done := make(chan bool)
		go func() {
			var none *Head
			none.engines = nil
			done <- true
		}()
		<-done
		return
	}
	choice := ""
	h, n, got := connected(t, &choice)
	again := exec.Command(os.Args[0], "-test.run=^TestRealCrash$")
	again.Env = append(os.Environ(), "MARSHAL_TEST_CRASH_IN="+n.Folder)
	if out, err := again.CombinedOutput(); err == nil {
		t.Fatalf("it did not crash: %s", out)
	}
	q, _ := h.Crashed(t.Context())
	if q == nil {
		t.Fatal("no question after a crash")
	}
	if q.Fields[0].Value != "runtime.nil_deref" || q.Fields[1].Value == "not known" {
		t.Errorf("the question shows %+v", q.Fields)
	}
	if o := h.AnswerCrash(t.Context(), q.ID, "once"); !o.Sent || len(*got) != 1 {
		t.Errorf("outcome %+v", o)
	}
}
