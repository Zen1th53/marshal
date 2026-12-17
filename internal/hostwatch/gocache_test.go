package hostwatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCacheFiles(t *testing.T, dir string, sizes ...int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "0a"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, n := range sizes {
		if err := os.WriteFile(filepath.Join(dir, "0a", fmt.Sprintf("f%d", i)), make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMeasureGoCache(t *testing.T) {
	dir := t.TempDir()
	writeCacheFiles(t, dir, 100, 2000)
	if got, ok := MeasureGoCache(context.Background(), dir, 10); !ok || got != (GoCacheSize{Bytes: 2100}) {
		t.Fatalf("size %+v %v", got, ok)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := MeasureGoCache(ctx, dir, 10); ok {
		t.Fatal("cancelled walk reported a size")
	}
	if _, ok := MeasureGoCache(context.Background(), "", 10); ok {
		t.Fatal("no cache dir reported a size")
	}
}

func TestMeasureGoCacheStopsAtBudget(t *testing.T) {
	dir := t.TempDir()
	writeCacheFiles(t, dir, 10, 10, 10, 10, 10)
	got, ok := MeasureGoCache(context.Background(), dir, 3)
	if !ok || !got.Large || got.Bytes != 30 {
		t.Fatalf("budgeted walk %+v %v, want large with 30 bytes counted", got, ok)
	}
	got, ok = MeasureGoCache(context.Background(), dir, 5)
	if !ok || got.Large || got.Bytes != 50 {
		t.Fatalf("walk within budget %+v %v", got, ok)
	}
}

func TestGoBuildCacheDir(t *testing.T) {
	t.Setenv("GOCACHE", "/x/go-build")
	if got := GoBuildCacheDir(); got != "/x/go-build" {
		t.Fatalf("GOCACHE dir %q", got)
	}
	t.Setenv("GOCACHE", "off")
	if got := GoBuildCacheDir(); got == "off" || filepath.Base(got) != "go-build" {
		t.Fatalf("GOCACHE=off dir %q", got)
	}
}

// The periodic host sample never measures the cache: only the Host view
// opening does, once per Every.
func TestGoCacheGaugeNoWalkOnPeriodicTick(t *testing.T) {
	g := &GoCacheGauge{Every: 6 * time.Hour}
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	walks := 0
	tick := func(open bool, n int) {
		for range n {
			now = now.Add(time.Second)
			if g.Observe(open, now) {
				walks++
				g.Finish(GoCacheSize{Bytes: 1}, true)
			}
		}
	}
	tick(false, 24*3600) // a day of samples with the Host view closed
	if walks != 0 {
		t.Fatalf("%d walks with the Host view closed", walks)
	}
	if _, known := g.Size(); known {
		t.Fatal("size known without a measurement")
	}
	tick(true, 3600) // the view opens and stays open for an hour
	if walks != 1 {
		t.Fatalf("%d walks for one opening", walks)
	}
	tick(false, 60)
	tick(true, 60) // reopened within Every: the measurement is kept
	if walks != 1 {
		t.Fatalf("%d walks after reopening within Every", walks)
	}
	tick(true, 7*3600) // left open past Every: still no timer walk
	if walks != 1 {
		t.Fatalf("%d walks while the view stayed open", walks)
	}
	tick(false, 1)
	tick(true, 1) // reopened after Every
	if walks != 2 {
		t.Fatalf("%d walks after reopening past Every", walks)
	}
}

func TestGoCacheGaugeRunningAndFailed(t *testing.T) {
	g := &GoCacheGauge{}
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	if !g.Observe(true, now) {
		t.Fatal("first opening did not measure")
	}
	g.Observe(false, now)
	if g.Observe(true, now.Add(GoCacheEvery+time.Second)) {
		t.Fatal("a second measurement started while one runs")
	}
	g.Finish(GoCacheSize{}, false)
	g.Observe(false, now)
	if !g.Observe(true, now.Add(time.Minute)) {
		t.Fatal("a failed measurement was not retried on the next opening")
	}
	g.Finish(GoCacheSize{Bytes: 7, Large: true}, true)
	if size, known := g.Size(); !known || size != (GoCacheSize{Bytes: 7, Large: true}) {
		t.Fatalf("size %+v %v", size, known)
	}
}
