package webboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The host gauges, the clock and an approval's age are not changes; a
// host flag the page reacts to, or anything else, is.
func TestChangeKeyIgnoresVitalsAndAges(t *testing.T) {
	base := func() vm.Board {
		b := fixtureRunning()
		b.System = vm.System{CPUPct: 12, MemPct: 40, DiskPct: 70, TempC: 50}
		b.Approvals = []vm.Approval{{ID: "ap-1", Status: "requested", CreatedAt: b.Now.Add(-time.Minute), ExpiresAt: b.Now.Add(time.Hour)}}
		return b
	}
	a := base()
	ka := frameKey(t, a)
	if _, ok := changeKey(mustEncode(t, FromBoard(a)), FromBoard(a)); !ok {
		t.Fatal("the change key did not find the frame's volatile parts")
	}
	for _, name := range []string{"running", "ready", "planning", "decision", "paused", "finished", "bare"} {
		b, _ := fixture(name)
		if _, ok := changeKey(mustEncode(t, FromBoard(b)), FromBoard(b)); !ok {
			t.Errorf("%s: the change key did not find the frame's volatile parts", name)
		}
	}
	same := base()
	same.Now, same.Top.Clock = same.Now.Add(17*time.Second), same.Top.Clock.Add(17*time.Second)
	same.System.CPUPct, same.System.MemPct, same.System.DiskPct, same.System.TempC = 93, 81, 71, 77
	if string(frameKey(t, same)) != string(ka) {
		t.Fatal("a clock tick, an approval's age or a host gauge changed the frame key")
	}
	if age := FromBoard(same).Approvals[0].AgeSec; age != 77 {
		t.Fatalf("the approval's age in the frame is %d, want 77", age)
	}
	for name, change := range map[string]func(*vm.Board){
		"low disk":      func(b *vm.Board) { b.System.LowDisk = true },
		"thermal guard": func(b *vm.Board) { b.System.ThermalGuard = true },
		"host notice":   func(b *vm.Board) { b.System.Notice = "hot" },
		"approval":      func(b *vm.Board) { b.Approvals[0].Status = "expired" },
		"from you":      func(b *vm.Board) { b.NowLine.FromYou = "accept the plan" },
		"top state":     func(b *vm.Board) { b.Top.State = "PAUSED" },
		"lane second":   func(b *vm.Board) { b.Lanes.Items[0].Elapsed += time.Second },
	} {
		b := base()
		change(&b)
		if string(frameKey(t, b)) == string(ka) {
			t.Errorf("%s did not change the frame key", name)
		}
	}
}

func mustEncode(t *testing.T, f Frame) []byte {
	t.Helper()
	body, err := encodeFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// streamRecorder is an event stream's response writer that keeps each
// write and its time.
type streamRecorder struct {
	mu     sync.Mutex
	header http.Header
	writes []streamWrite
}

type streamWrite struct {
	at   time.Time
	text string
}

func (r *streamRecorder) Header() http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.header == nil {
		r.header = http.Header{}
	}
	return r.header
}
func (r *streamRecorder) WriteHeader(int) {}
func (r *streamRecorder) Flush()          {}
func (r *streamRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, streamWrite{time.Now(), string(p)})
	return len(p), nil
}

func (r *streamRecorder) events(kind string) []streamWrite {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []streamWrite
	for _, w := range r.writes {
		if strings.Contains(w.text, "event: "+kind+"\n") {
			out = append(out, w)
		}
	}
	return out
}

// An open Board whose host gauges, clock and approval age move every
// second, and nothing else, sends its first frame and then no frame for a
// minute: the gauges come as vitals events, at most every 5 s. A real
// change still arrives within the producer's idle poll (1 s). The settings
// capabilities are read again only when their revision moves or after
// their max age, not per frame.
func TestIdleBoardSendsNoFrameForAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var mu sync.Mutex
		b := fixtureRunning()
		b.Approvals = []vm.Approval{{ID: "ap-1", Status: "requested", CreatedAt: start.Add(-time.Minute), ExpiresAt: start.Add(time.Hour)}}
		var calls atomic.Int64
		src := func() vm.Board {
			n := int(calls.Add(1))
			mu.Lock()
			out := b
			mu.Unlock()
			out.Now, out.Top.Clock = time.Now(), time.Now()
			out.System = vm.System{CPUPct: n % 97, MemPct: 30 + n%7, DiskPct: 60 + n%3, TempC: 40 + n%5}
			return out
		}
		var reads atomic.Int64
		var settingsRev atomic.Uint64
		ctx, cancel := context.WithCancel(context.Background())
		s := &Server{ctx: ctx, cancel: cancel, done: make(chan struct{}), subs: map[chan struct{}]struct{}{}, token: "bearer", source: src,
			links: map[string]time.Time{}, spent: map[string]bool{}}
		config := &SettingsConfig{Revision: settingsRev.Load, Source: func() SettingsState {
			reads.Add(1)
			return SettingsState{ProjectID: "project", Fence: "fence", Capabilities: []SettingCapability{{Op: "settings/set", Target: Target{"setting", "rework-limit"}, Revision: 1}}}
		}}
		s.settingsRead = &frameSettingsRead{config: config}
		s.settings.Store(config)

		q := httptest.NewRequest(http.MethodGet, "/api/events", nil)
		qctx, qcancel := context.WithCancel(context.Background())
		q = q.WithContext(qctx)
		q.Header.Set("Authorization", "Bearer bearer")
		w := &streamRecorder{}
		served := make(chan struct{})
		go func() { defer close(served); s.serveEvents(w, q) }()
		defer func() {
			qcancel()
			cancel()
			<-served
			synctest.Wait()
		}()

		time.Sleep(time.Minute)
		synctest.Wait()
		frames := w.events("board")
		if len(frames) != 1 {
			t.Fatalf("an idle Board sent %d frames in a minute, want only the first", len(frames))
		}
		vitals := w.events("vitals")
		if len(vitals) < 10 || len(vitals) > 12 {
			t.Fatalf("%d vitals events in a minute, want one about every 5 s", len(vitals))
		}
		for n := 1; n < len(vitals); n++ {
			if gap := vitals[n].at.Sub(vitals[n-1].at); gap < vitalsEvery {
				t.Fatalf("two vitals events %v apart", gap)
			}
		}
		var v map[string]int
		data := strings.TrimSuffix(strings.SplitN(vitals[len(vitals)-1].text, "data: ", 2)[1], "\n\n")
		if err := json.Unmarshal([]byte(data), &v); err != nil || len(v) != 4 || v["cpuPct"] == 0 && v["memPct"] == 0 {
			t.Fatalf("vitals event %q: %v", data, err)
		}
		if n := reads.Load(); n < 2 || n > 6 {
			t.Fatalf("the settings were read %d times in a minute, want about one per max age (%v)", n, frameSettingsMaxAge)
		}

		// A real change arrives within the idle poll.
		mu.Lock()
		b.NowLine.FromYou = "accept the plan"
		mu.Unlock()
		changedAt := time.Now()
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()
		frames = w.events("board")
		if len(frames) != 2 || !strings.Contains(frames[1].text, "accept the plan") || frames[1].at.Sub(changedAt) > time.Second {
			t.Fatalf("the change was not pushed within a second: %d frames", len(frames))
		}
		// A new settings revision is read on the next frame.
		before := reads.Load()
		settingsRev.Add(1)
		time.Sleep(1100 * time.Millisecond)
		synctest.Wait()
		if reads.Load() == before {
			t.Fatal("a new settings revision was not read")
		}

	})
}

// The page reads a vitals event into the frame on screen: the same widgets
// show the new gauges, the frame's own time stays (testdata/vitals.cjs).
func TestPageAppliesVitals(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	if out, err := exec.Command(node, "testdata/vitals.cjs").CombinedOutput(); err != nil {
		t.Fatalf("vitals on the page: %v\n%s", err, out)
	}
}
