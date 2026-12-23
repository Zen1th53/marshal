//go:build governed

package doctor

import (
	"strings"
	"testing"
)

// The start refuses on a Mac and sends the owner to the doctor: its plain
// report must say what is missing and what works.
func TestDoctorExplainsTheRefusalOnAMac(t *testing.T) {
	report := Report{Verdict: Pass}
	probeMacIsolation("linux", reportAdder(&report))
	if len(report.Results) != 0 {
		t.Fatalf("Linux got the Mac's explanation: %+v", report.Results)
	}
	probeMacIsolation("darwin", reportAdder(&report))
	text := strings.Join(strings.Fields(report.FormattedText()), " ")
	if report.Verdict != Fail || !strings.Contains(text, "exists only on Linux") || !strings.Contains(text, "the default edition of Marshal works on this Mac") {
		t.Fatalf("verdict %s:\n%s", report.Verdict, report.FormattedText())
	}
}
