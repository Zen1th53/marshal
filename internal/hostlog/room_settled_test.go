package hostlog

import (
	"context"
	"errors"
	"testing"
)

// A session whose process was refused at its start is over, like one that ended.
func TestSessionOfARefusedStartIsCut(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		states []CheckpointState
		cut    bool
	}{
		{[]CheckpointState{CheckpointStarting}, false},
		{[]CheckpointState{CheckpointStarting, CheckpointRefused}, true},
		{[]CheckpointState{CheckpointStarting, CheckpointRunning}, false},
		{[]CheckpointState{CheckpointStarting, CheckpointRunning, CheckpointEnded}, true},
	} {
		s := openTest(t, testPath(t), Options{})
		appendTest(t, s, "s", "a")
		for _, state := range tc.states {
			if _, _, err := s.SaveCheckpoint(ctx, "s", 1, state, ""); err != nil {
				t.Fatal(err)
			}
		}
		page, err := s.Read(ctx, Cursor{Session: "s"}, 1)
		if err != nil {
			t.Fatal(err)
		}
		err = s.CutSettled(ctx, "s", page.Head, Payload("{}"))
		if tc.cut && err != nil || !tc.cut && !errors.Is(err, ErrUnsettled) {
			t.Errorf("after %v: %v", tc.states, err)
		}
		closeTest(t, s)
	}
}

// A cut of a whole session is all or nothing: a step that fails leaves every
// record, and the next try removes them.
func TestInterruptedCutOfASettledSessionIsAbsent(t *testing.T) {
	for _, step := range []string{"begin", "remove records", "save snapshot", "before commit"} {
		t.Run(step, func(t *testing.T) {
			path := testPath(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			armed := false
			s := openTest(t, path, Options{step: func(name string) {
				if armed && name == step {
					cancel()
				}
			}})
			appendTest(t, s, "s", "a", "b", "c")
			for _, state := range []CheckpointState{CheckpointStarting, CheckpointRunning, CheckpointEnded} {
				if _, _, err := s.SaveCheckpoint(context.Background(), "s", 1, state, ""); err != nil {
					t.Fatal(err)
				}
			}
			before, err := s.Read(context.Background(), Cursor{Session: "s"}, 100)
			if err != nil {
				t.Fatal(err)
			}
			armed = true
			if err := s.CutSettled(ctx, "s", before.Head, Payload("sum")); err == nil {
				t.Fatal("the interrupted cut reports success")
			}
			armed = false
			after, err := s.Read(context.Background(), Cursor{Session: "s"}, 100)
			if err != nil || after.CutThrough != 0 || len(after.Records) != len(before.Records) || len(after.Snapshot) != 0 {
				t.Fatalf("half a cut stays: through %d, %d records, %v", after.CutThrough, len(after.Records), err)
			}
			if err := s.CutSettled(context.Background(), "s", before.Head, Payload("sum")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
