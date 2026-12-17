package webboard

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Passive frames reuse the last capability read while neither the frame
// revision nor the source's revision moved, at most frameSettingsMaxAge; a
// source without a revision is read again after frameSettingsEvery, as
// before. Action admission never uses this cache.
func TestFrameSettingsCachedByRevision(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var reads atomic.Int64
			var rev atomic.Uint64
			config := &SettingsConfig{Source: func() SettingsState {
				reads.Add(1)
				return SettingsState{ProjectID: "project", Fence: "fence", Capabilities: []SettingCapability{{Op: "settings/set", Target: Target{"setting", "rework-limit"}, Revision: 1}}}
			}}
			if tracked {
				config.Revision = rev.Load
			}
			s := &Server{ctx: ctx, cancel: cancel, token: "bearer"}
			s.settingsRead = &frameSettingsRead{config: config}
			frameRev := uint64(1)
			frame := func() {
				if st := s.frameSettings(&frameRev); st == nil || len(st.Capabilities) != 1 || st.Capabilities[0].Token == "" {
					t.Fatalf("frame settings: %+v", st)
				}
				synctest.Wait()
			}
			want := func(n int64, why string) {
				t.Helper()
				if got := reads.Load(); got != n {
					t.Fatalf("tracked=%v %s: %d reads, want %d", tracked, why, got, n)
				}
			}
			frame()
			want(1, "first frame")
			for range 10 {
				time.Sleep(time.Second)
				frame()
			}
			if !tracked {
				want(6, "untracked, one read per 2 s")
				return
			}
			want(1, "same revisions for 10 s")
			rev.Add(1)
			frame()
			want(2, "a new source revision")
			frameRev++
			frame()
			want(3, "a new frame revision")
			time.Sleep(frameSettingsMaxAge)
			frame()
			want(4, "past the max age")
			// Admission reads the source every time.
			if _, g := s.readSettingsAuthority(ctx, config); g != 0 || reads.Load() != 5 {
				t.Fatalf("admission did not read the source: %d", reads.Load())
			}
		})
	}
}
