package usage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A cached agy reading keeps the time it was read: a later call must not
// stamp it "now", or a reading taken before a limit would look newer than
// the limit and override it. The reading is also saved for another Marshal
// process, which reads it back without running agy.
func TestAgyReadingKeepsItsObservationTime(t *testing.T) {
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	saved, savedUsage := agyModelsLister, agyUsageLister
	t.Cleanup(func() { agyModelsLister, agyUsageLister = saved, savedUsage; resetAgyOffer() })
	resetAgyOffer()
	agyModelsLister = agyListing("gemini-4-neon-high")
	calls := 0
	agyUsageLister = func(context.Context) ([]byte, error) {
		calls++
		return []byte(agyWorkstationUsage), nil
	}
	read, _ := time.Parse(time.RFC3339, "2026-11-21T16:37:00Z")
	seen := filepath.Join(t.TempDir(), "private", "seen.json")
	if q := readAgy(read, seen); !q.Known || !q.AsOf.Equal(read) {
		t.Fatalf("first read = %+v", q)
	}
	later := read.Add(90 * time.Second)
	q := readAgy(later, seen)
	if calls != 1 || !q.AsOf.Equal(read) {
		t.Fatalf("cached read: calls %d, AsOf %v, want %v", calls, q.AsOf, read)
	}
	// A limit hit between the read and the cached call is newer than it.
	if FamilyRoomAfter(q, "gemini-4-neon-high", read.Add(30*time.Second), later) {
		t.Fatal("a reading older than the limit overrode it")
	}
	if !FamilyRoomAfter(q, "gemini-4-neon-high", read.Add(-time.Minute), later) {
		t.Fatal("a reading newer than the limit did not override it")
	}
	// Another process: no reading in memory, the saved one is read back.
	resetAgyOffer()
	got, ok := CachedAgy(later, seen)
	if !ok || !got.AsOf.Equal(read) || calls != 1 {
		t.Fatalf("saved reading = %+v %v (calls %d)", got, ok, calls)
	}
	if info, err := os.Stat(filepath.Join(filepath.Dir(seen), "agy-usage.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved reading file: %v %v", info, err)
	}
	if _, ok := CachedAgy(later, filepath.Join(t.TempDir(), "none.json")); ok {
		t.Fatal("a reading came from nowhere")
	}
}

func TestFamilyRoomAfter(t *testing.T) {
	now, _ := time.Parse(time.RFC3339, "2026-11-21T16:37:00Z")
	q := Quota{Provider: "agy", Known: true, AsOf: now.Add(-time.Minute), Windows: parseAgyUsage([]byte(agyWorkstationUsage), now)}
	limit := now.Add(-time.Hour)
	if !FamilyRoomAfter(q, MarshalFamilyModel("agy"), limit, now) {
		t.Fatal("room after the limit")
	}
	stale := q
	stale.Stale = true
	old := q
	old.AsOf = now.Add(-FreshFor - time.Minute)
	for name, tc := range map[string]struct {
		q       Quota
		model   string
		limitAt time.Time
	}{
		"no limit time":          {q, MarshalFamilyModel("agy"), time.Time{}},
		"read before the limit":  {q, MarshalFamilyModel("agy"), now},
		"stale":                  {stale, MarshalFamilyModel("agy"), limit},
		"old":                    {old, MarshalFamilyModel("agy"), limit},
		"spent family":           {q, "claude-opus-5-5-high", limit},
		"no per-family provider": {q, MarshalFamilyModel("codex"), limit},
	} {
		if FamilyRoomAfter(tc.q, tc.model, tc.limitAt, now) {
			t.Errorf("%s overrode the cooldown", name)
		}
	}
	offer := Quota{Offer: []ModelGroup{{Name: "Gemini 4", Offered: false}, {Name: "Flash", Offered: true}}}
	if offered, listed := offer.FamilyOffered("gemini-4-neon-high"); offered || !listed {
		t.Fatalf("Gemini 4 = %v %v", offered, listed)
	}
	if _, listed := offer.FamilyOffered("claude-opus-5-5-high"); listed {
		t.Fatal("Claude is not in the offer")
	}
}
