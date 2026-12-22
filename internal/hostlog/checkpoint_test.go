package hostlog

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func saveCheckpointTest(t *testing.T, s *Store, generation uint64, state CheckpointState, moves bool) {
	t.Helper()
	c, moved, err := s.SaveCheckpoint(context.Background(), "s", generation, state, "because")
	if err != nil || moved != moves || moves && (c.State != state || c.Generation != generation) {
		t.Fatalf("%s of process %d: %+v %v %v", state, generation, c, moved, err)
	}
}

func refuseStartTest(t *testing.T, s *Store, generation uint64) {
	t.Helper()
	if _, moved, err := s.SaveCheckpoint(context.Background(), "s", generation, CheckpointStarting, ""); !errors.Is(err, ErrCheckpoint) || moved {
		t.Fatalf("process %d was started again: %v", generation, err)
	}
}

func checkpointTest(t *testing.T, s *Store) Checkpoint {
	t.Helper()
	return must(s.Checkpoints(context.Background()))(t)["s"]
}

func TestCheckpointFollowsOneProcess(t *testing.T) {
	s := openTest(t, testPath(t), Options{})
	if all := must(s.Checkpoints(context.Background()))(t); len(all) != 0 {
		t.Fatalf("a new journal has %+v", all)
	}
	saveCheckpointTest(t, s, 1, CheckpointStarting, true)
	refuseStartTest(t, s, 1)
	saveCheckpointTest(t, s, 1, CheckpointRunning, true)
	refuseStartTest(t, s, 1)
	saveCheckpointTest(t, s, 2, CheckpointStarting, true)
	// What an older process still reports says nothing about the new one.
	saveCheckpointTest(t, s, 1, CheckpointRunning, false)
	saveCheckpointTest(t, s, 1, CheckpointEnded, false)
	saveCheckpointTest(t, s, 1, CheckpointRefused, false)
	saveCheckpointTest(t, s, 2, CheckpointEnded, true)
	saveCheckpointTest(t, s, 2, CheckpointRunning, false) // it ended at once
	saveCheckpointTest(t, s, 2, CheckpointRefused, true)
	saveCheckpointTest(t, s, 2, CheckpointEnded, false) // the reason stays
	saveCheckpointTest(t, s, 2, CheckpointStarting, true)
	saveCheckpointTest(t, s, 2, CheckpointLost, false) // only LoseProcess says so

	var states []string
	for _, r := range must(s.Read(context.Background(), Cursor{Session: "s"}, 100))(t).Records {
		if r.Kind != RecordCheckpoint {
			t.Errorf("a record %q", r.Kind)
		}
		states = append(states, string(r.Payload))
	}
	if len(states) != 6 || !strings.Contains(states[4], `"refused"`) || !strings.Contains(states[4], "because") {
		t.Errorf("records %q", states)
	}
	for name, bad := range map[string]func() error{
		"no number":     func() error { _, _, err := s.SaveCheckpoint(t.Context(), "s", 0, CheckpointEnded, ""); return err },
		"no session":    func() error { _, _, err := s.SaveCheckpoint(t.Context(), "", 1, CheckpointEnded, ""); return err },
		"a long reason": func() error { _, _, err := s.LoseProcess(t.Context(), "s", strings.Repeat("x", 5000)); return err },
	} {
		if err := bad(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDeadHostIsSettledOnce(t *testing.T) {
	for state, want := range map[CheckpointState]CheckpointState{CheckpointStarting: CheckpointCutOff, CheckpointRunning: CheckpointLost, CheckpointEnded: CheckpointEnded} {
		t.Run(string(state), func(t *testing.T) {
			path := testPath(t)
			s := openTest(t, path, Options{})
			if _, there, err := s.LoseProcess(t.Context(), "s", "gone"); err != nil || there {
				t.Fatalf("a session without a process: %v %v", there, err)
			}
			saveCheckpointTest(t, s, 3, CheckpointStarting, true)
			if state != CheckpointStarting {
				saveCheckpointTest(t, s, 3, state, true)
			}
			// The host that runs the process loses nothing.
			if c := must2(s.LoseProcess(t.Context(), "s", "gone"))(t); c.State != state {
				t.Fatalf("its own process is %s", c.State)
			}
			closeTest(t, s)

			s = openTest(t, path, Options{})
			unfinished := state != CheckpointEnded
			if c := checkpointTest(t, s); c.Unfinished(s.HostEpoch()) != unfinished {
				t.Fatalf("%+v", c)
			}
			if unfinished {
				refuseStartTest(t, s, 4) // not before it is settled
			}
			for range 2 {
				if c := must2(s.LoseProcess(t.Context(), "s", "gone"))(t); c.State != want || c.Generation != 3 {
					t.Fatalf("settled as %+v", c)
				}
			}
			head := must(s.Read(t.Context(), Cursor{Session: "s"}, 100))(t).Head
			closeTest(t, s)

			// A third host finds it settled.
			s = openTest(t, path, Options{})
			if c := must2(s.LoseProcess(t.Context(), "s", "again"))(t); c.State != want || c.Unfinished(s.HostEpoch()) {
				t.Fatalf("settled again as %+v", c)
			}
			if again := must(s.Read(t.Context(), Cursor{Session: "s"}, 100))(t).Head; again != head {
				t.Fatalf("%d records after %d", again, head)
			}
			saveCheckpointTest(t, s, 4, CheckpointStarting, true)
		})
	}
}

func must2(c Checkpoint, _ bool, err error) func(*testing.T) Checkpoint { return must(c, err) }
