package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgyExpiredFamilyKeepsItsBinding(t *testing.T) {
	out := fmt.Sprintf("Gemini 4 Argon Models\tweekly\t80%%\t%s\nGemini Models\t5-hour\t0%%\t%s\n",
		now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	for _, at := range []time.Time{now, now.Add(-time.Minute)} {
		windows := liveAgyWindows(parseAgyUsage([]byte(out), at), now)
		q := Quota{Provider: "agy", Known: true, Windows: windows}
		if wins, matched := q.ModelWindows("gemini-4-argon-high"); !matched || len(wins) != 1 || wins[0].Label != "Gemini 4 Argon wk" || !resetWindow(wins[0], now) {
			t.Errorf("read at %s: Argon windows = %+v, matched %v", at, wins, matched)
		}
	}
}

func TestProviderCacheWritesDoNotFollowSymlinks(t *testing.T) {
	event := []byte(fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.8,"resetsAt":%d}}}}`, now.Add(time.Hour).Unix()))
	for _, name := range []string{"agy-offer", "agy-usage", "claude"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "private")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "untouched")
			if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			cache := filepath.Join(dir, "cache.json")
			link := cache
			if name == "claude" {
				link += ".tmp"
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "agy-offer":
				resetAgyOffer()
				t.Cleanup(resetAgyOffer)
				oldModels, oldUsage := agyModelsLister, agyUsageLister
				t.Cleanup(func() { agyModelsLister, agyUsageLister = oldModels, oldUsage })
				agyModelsLister = func(context.Context) ([]byte, error) { return []byte("gemini-4-neon-high\n"), nil }
				agyUsageLister = func(context.Context) ([]byte, error) { return nil, nil }
				t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
				ReadAgyContext(t.Context(), now, cache)
			case "agy-usage":
				saveAgyReading(cache, now, []Window{{Label: "Gemini wk", ResetsAt: now.Add(time.Hour)}})
			case "claude":
				recordClaudeRateLimitAt(event, now, cache)
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != "original" {
				t.Errorf("unrelated file changed to %q, %v", data, err)
			}
			info, err := os.Lstat(cache)
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				t.Errorf("cache file = %v, %v", info, err)
			}
		})
	}
}

func TestClaudeEventDisplaysExactlyTwentyPercent(t *testing.T) {
	event := []byte(fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.8,"resetsAt":%d}}}}`, now.Add(time.Hour).Unix()))
	cache := filepath.Join(t.TempDir(), "private", "claude.json")
	recordClaudeRateLimitAt(event, now, cache)
	q, _ := readClaudeEvents(now, cache)
	if w, ok := q.Binding(); !ok || w.LeftPercent != 20 || w.LeftShown() != "20" {
		t.Fatalf("binding = %+v, %v (shown %s)", w, ok, w.LeftShown())
	}
}
