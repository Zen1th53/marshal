package app

import (
	"fmt"
	"strings"
	"testing"
)

// A long notice about the start does not push the others out, and those over
// the limit are counted.
func TestStartNoticesAreCutOneByOneAndCounted(t *testing.T) {
	if got := startNotices(nil); got != "" {
		t.Errorf("no notices read %q", got)
	}
	notices := []string{"first " + strings.Repeat("long ", 400)}
	for i := 2; i <= hostNoticeCount+3; i++ {
		notices = append(notices, fmt.Sprintf("notice-%d.", i))
	}
	got := startNotices(notices)
	for i := 2; i <= hostNoticeCount; i++ {
		if !strings.Contains(got, fmt.Sprintf("notice-%d.", i)) {
			t.Errorf("notice %d was lost in %q", i, got)
		}
	}
	if !strings.HasSuffix(got, " And 3 more like these.") || strings.Contains(got, fmt.Sprintf("notice-%d.", hostNoticeCount+1)) {
		t.Errorf("the end reads %q", got[max(0, len(got)-120):])
	}
	if first, _, _ := strings.Cut(got, " notice-2."); len(first) > hostNoticeBytes+len("…") || !strings.HasSuffix(first, "…") {
		t.Errorf("the long notice has %d bytes", len(first))
	}
	if all := startNotices(notices[:hostNoticeCount]); strings.Contains(all, "more like these") {
		t.Errorf("nothing was left out of %q", all)
	}
}
