package boardevents

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFeedHandsEachEventOutOnceInOrder(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 9, 15, 16, 0, 0, time.UTC)
	if got, err := TakeUnseen(root, "marshal"); err != nil || got != nil {
		t.Fatalf("empty feed = %q, %v", got, err)
	}
	for _, text := range []string{"You typed /marshal build t1 on the Board: Building t1.", "Task t1: building -> built, waits for review"} {
		if err := Append(root, text, at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := TakeUnseen(root, "marshal")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		at.Local().Format("15:04") + " You typed /marshal build t1 on the Board: Building t1.",
		at.Local().Format("15:04") + " Task t1: building -> built, waits for review",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events = %q, want %q", got, want)
	}
	if again, _ := TakeUnseen(root, "marshal"); again != nil {
		t.Fatalf("events handed out twice: %q", again)
	}
	_ = Append(root, "Task t1: merged", at)
	if next, _ := TakeUnseen(root, "marshal"); len(next) != 1 || !strings.HasSuffix(next[0], "Task t1: merged") {
		t.Fatalf("next look = %q", next)
	}
}

func TestFeedCapsALongBacklogWithACount(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	for i := 1; i <= MaxShown+7; i++ {
		if err := Append(root, fmt.Sprintf("event %d", i), at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := TakeUnseen(root, "marshal")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxShown+1 || got[0] != "7 earlier events not shown" || !strings.HasSuffix(got[len(got)-1], fmt.Sprintf("event %d", MaxShown+7)) || !strings.HasSuffix(got[1], "event 8") {
		t.Fatalf("capped look = %q", got)
	}
}

func TestEventIsOneBoundedLine(t *testing.T) {
	long := "first line\nsecond\tline " + strings.Repeat("x", 400)
	got := OneLine(long)
	if strings.ContainsAny(got, "\n\t") || len([]rune(got)) != MaxTextRunes || !strings.HasPrefix(got, "first line second line x") || !strings.HasSuffix(got, "…") {
		t.Fatalf("one line = %q", got)
	}
	root := t.TempDir()
	if err := Append(root, "  \n ", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := TakeUnseen(root, "marshal"); got != nil {
		t.Fatalf("blank event recorded: %q", got)
	}
}

func TestFeedStartedAgainIsReadFromItsStart(t *testing.T) {
	root := t.TempDir()
	at := time.Now()
	for i := 0; i < 3; i++ {
		_ = Append(root, "old", at)
	}
	_, _ = TakeUnseen(root, "marshal")
	if err := removeFeed(root); err != nil {
		t.Fatal(err)
	}
	_ = Append(root, "new", at)
	if got, _ := TakeUnseen(root, "marshal"); len(got) != 1 || !strings.HasSuffix(got[0], "new") {
		t.Fatalf("after restart = %q", got)
	}
}

func removeFeed(root string) error { return os.Remove(Path(root)) }

func TestReportedEventIsMarkedForThePlanner(t *testing.T) {
	root := t.TempDir()
	at := time.Now()
	_ = AppendFrom(root, "Task t1: stopped (do X)", true, at)
	_ = Append(root, "Task t2: merged", at)
	got, _ := TakeUnseen(root, "marshal")
	if len(got) != 2 || !strings.Contains(got[0], ReportedPrefix+"Task t1") || strings.Contains(got[1], "reported by") {
		t.Fatalf("lines = %q", got)
	}
}
