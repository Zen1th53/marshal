package install

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestReportIsKeptAndDownloadedWithoutSending(t *testing.T) {
	choice := ""
	h, _, got := connected(t, &choice)
	d, err := h.PrepareReportWithContact("It stops at "+home(t)+"/x\nsecond line", " me@example.org\n")
	if err != nil {
		t.Fatal(err)
	}
	if last := d.Fields[len(d.Fields)-1]; last != (Field{"How to reach you", "me@example.org"}) {
		t.Errorf("the last field is %+v", last)
	}
	first, again := h.KeepBugReport(d.ID), h.KeepBugReport(d.ID)
	if first.Sent || first.File == "" || first != again {
		t.Fatalf("kept %+v, then %+v", first, again)
	}
	written, err := os.ReadFile(first.File)
	if err != nil {
		t.Fatal(err)
	}
	name, content, err := h.BugReportFile(d.ID)
	if err != nil || !strings.HasSuffix(name, ".json") || string(content) != string(written) {
		t.Errorf("the download %q differs from the file: %v", name, err)
	}
	noPrivateText(t, string(content))
	if len(*got) != 0 {
		t.Fatal("it was sent")
	}
	if o := h.SendBugReport(t.Context(), d.ID); !o.Sent || !strings.Contains((*got)[0].body, `"contact":"me@example.org"`) {
		t.Errorf("sent afterwards: %+v", o)
	}

	all := h.EarlierReports()
	if len(all) != 2 || !all[0].Sent || all[1].Sent || all[1].File != first.File || all[0].About != "It stops at ~/x" {
		t.Errorf("earlier reports: %+v", all)
	}
	os.Remove(first.File)
	if all := h.EarlierReports(); all[1].File != "" || strings.Contains(all[1].Sentence, first.File) {
		t.Error("a file that is gone is still offered")
	}

	empty, _ := h.PrepareReportWithContact("", "")
	if o := h.KeepBugReport(empty.ID); o.File != "" || o.Sentence == "" {
		t.Errorf("an empty report: %+v", o)
	}
	if _, _, err := h.BugReportFile("unknown"); err == nil {
		t.Error("an unknown report was given out")
	}
}

func TestIssueHoldsNoWordsOfTheUser(t *testing.T) {
	choice := ""
	h, _, _ := connected(t, &choice)
	d, _ := h.PrepareReportWithContact("private words", "me@example.org")
	u, err := url.Parse(d.Issue)
	if err != nil || u.Host != "github.com" || u.Path != "/Zen1th53/marshal/issues/new" {
		t.Fatalf("%q, %v", d.Issue, err)
	}
	t.Log(u.Query().Get("title") + "\n" + u.Query().Get("body"))
	for _, private := range []string{"private", "example.org", "project"} {
		if strings.Contains(d.Issue, private) {
			t.Errorf("%q is in the address", private)
		}
	}
}

func TestCrashIsAmongTheEarlierReports(t *testing.T) {
	choice := ""
	h, n, _ := connected(t, &choice)
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	h.AnswerCrash(t.Context(), q.ID, "once")
	if all := h.EarlierReports(); len(all) != 1 || !all[0].Sent || all[0].About == "" {
		t.Errorf("earlier reports: %+v", all)
	}
}

// Signs that nobody can see go out of the words, and a blank line can be left where
// they stood.
func TestReportBeginsWithItsFirstWords(t *testing.T) {
	h, _, got := connected(t, new(string))
	d, err := h.PrepareReportWithContact("\x00\n \x1b[31m\x1b[0m\nThe window stays empty\nand white\n\x07\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if o := h.SendBugReport(t.Context(), d.ID); !o.Sent {
		t.Fatalf("outcome %+v", o)
	}
	var body struct{ Summary, Details string }
	if err := json.Unmarshal([]byte((*got)[0].body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Summary != "The window stays empty" || body.Details != "The window stays empty\nand white" || d.Fields[0].Value != body.Details {
		t.Errorf("shown %q, sent %+v", d.Fields[0].Value, body)
	}
}

func TestReportWithoutVisibleWordsStaysHere(t *testing.T) {
	h, n, got := connected(t, new(string))
	for _, words := range []string{"\x00", "\x1b[31m\x1b[0m\n\x07", " \u202e \n\t"} {
		d, err := h.PrepareReportWithContact(words, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range []Outcome{h.SendBugReport(t.Context(), d.ID), h.KeepBugReport(d.ID)} {
			if o.Sent || o.File != "" || o.Sentence != "Write what happened first." {
				t.Errorf("%q: %+v", words, o)
			}
		}
		if _, _, err := h.BugReportFile(d.ID); err == nil {
			t.Errorf("%q was given out", words)
		}
	}
	if files, _ := os.ReadDir(n.Folder); len(*got) != 0 || len(files) != 0 {
		t.Errorf("%d sent, %d files", len(*got), len(files))
	}
}
