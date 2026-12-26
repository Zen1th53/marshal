package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

const secretValue = "a-value-from-the-environment"

// received is one report as the played server got it.
type received struct {
	path, body string
	header     http.Header
}

// connected returns a head with a played server, and what that server gets.
func connected(t *testing.T, choice *string) (*Head, Needs, *[]received) {
	t.Helper()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	t.Setenv("MARSHAL_TEST_VALUE", secretValue)
	var got []received
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, received{r.URL.Path, string(body), r.Header})
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)
	n := Needs{
		Folder: t.TempDir(), ReportAddress: server.URL,
		Engines: func(context.Context) []Engine {
			return []Engine{{Name: "Claude Code"}, {Name: "Codex", Usable: true, Found: true}}
		},
		GitIdentity: func(context.Context) (string, string) { return "A Name", "a@example.org" },
		LastLines:   func() []string { return []string{"opened " + home(t) + "/project", "a \x1bturn failed\r"} },
		CrashChoice: func() (string, error) { return *choice, nil },
		KeepCrashChoice: func(c string) error {
			*choice = c
			return nil
		},
	}
	h := New()
	h.Connect(n)
	return h, n, &got
}

func home(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// leaveCrash writes the trace of a made-up panic, with the home folder and a
// value of the environment in its message and in a path.
func leaveCrash(t *testing.T, folder string) {
	t.Helper()
	defer func() {
		trace := fmt.Sprintf("panic: %v\n\n%s\t%s/marshal/%s.go:1\n", recover(), debug.Stack(), home(t), secretValue)
		if err := os.WriteFile(filepath.Join(folder, "crash-1.trace"), []byte(trace), 0o600); err != nil {
			t.Error(err)
		}
	}()
	panic("cannot open " + home(t) + "/letters.txt with " + secretValue)
}

func noPrivateText(t *testing.T, text string) {
	t.Helper()
	for _, private := range []string{home(t), secretValue, "letters.txt"} {
		if strings.Contains(text, private) {
			t.Errorf("%q is in %s", private, text)
		}
	}
}

func TestCrashIsAskedAndSentOnce(t *testing.T) {
	choice := ""
	h, n, got := connected(t, &choice)
	leaveCrash(t, n.Folder)

	q, o := h.Crashed(t.Context())
	if q == nil || o != nil {
		t.Fatalf("question %+v, outcome %+v", q, o)
	}
	noPrivateText(t, fmt.Sprint(q.Fields))
	if len(*got) != 0 {
		t.Fatal("sent before the answer")
	}
	if o := h.AnswerCrash(t.Context(), q.ID, "once"); !o.Sent {
		t.Fatalf("outcome %+v", o)
	}
	if len(*got) != 1 || (*got)[0].path != "/v1/crash-reports" {
		t.Fatalf("the server got %+v", *got)
	}
	body := (*got)[0].body
	noPrivateText(t, body)
	var report struct {
		Class string   `json:"error_class"`
		Stack []string `json:"stack"`
	}
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatal(err)
	}
	if report.Class != "panic.value" || len(report.Stack) == 0 || !strings.HasSuffix(report.Stack[0], "install.leaveCrash") {
		t.Errorf("the report holds %+v", report)
	}
	for _, f := range report.Stack {
		if !strings.HasPrefix(f, "github.com/Zen1th53/marshal/") {
			t.Errorf("%s is not Marshal's own", f)
		}
	}
	if choice != "" {
		t.Errorf("the choice %q was kept", choice)
	}
	if q, o := h.Crashed(t.Context()); q != nil || o != nil {
		t.Error("the same crash comes up again")
	}
}

func TestKeptChoices(t *testing.T) {
	choice := ""
	h, n, got := connected(t, &choice)
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	h.AnswerCrash(t.Context(), q.ID, "always")
	leaveCrash(t, n.Folder)
	if q, o := h.Crashed(t.Context()); q != nil || o == nil || !o.Sent {
		t.Errorf("after always: question %+v, outcome %+v", q, o)
	}
	if len(*got) != 2 {
		t.Errorf("sent %d reports, want 2", len(*got))
	}
	choice = "never"
	leaveCrash(t, n.Folder)
	if q, o := h.Crashed(t.Context()); q != nil || o != nil || len(*got) != 2 {
		t.Errorf("after never: question %+v, outcome %+v, %d sent", q, o, len(*got))
	}
}

func TestChoiceIsKeptWhenTheCrashIsGone(t *testing.T) {
	choice := ""
	h, n, got := connected(t, &choice)
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	os.Remove(filepath.Join(n.Folder, "crash-1.trace"))
	if o := h.AnswerCrash(t.Context(), q.ID, "never"); o.Sent || choice != "never" || len(*got) != 0 {
		t.Errorf("outcome %+v, choice %q, %d sent", o, choice, len(*got))
	}
}

func TestSwitchedOff(t *testing.T) {
	choice := "always"
	h, n, got := connected(t, &choice)
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")

	leaveCrash(t, n.Folder)
	_, crash := h.Crashed(t.Context())
	draft, err := h.PrepareReportWithContact("the window stays empty", "")
	if err != nil {
		t.Fatal(err)
	}
	bug := h.SendBugReport(t.Context(), draft.ID)
	for _, o := range []*Outcome{crash, &bug} {
		if o == nil || o.Sent || o.File == "" || !strings.Contains(o.Sentence, o.File) {
			t.Fatalf("outcome %+v", o)
		}
		written, err := os.ReadFile(o.File)
		if err != nil {
			t.Fatal(err)
		}
		noPrivateText(t, string(written))
	}
	if len(*got) != 0 {
		t.Errorf("the server got %+v", *got)
	}
}

func TestBugReportIsSentAsShown(t *testing.T) {
	choice := ""
	h, _, got := connected(t, &choice)
	words := "It stops at " + home(t) + "/project.\r\nAPI_KEY=0123456789abcdef"
	draft, err := h.PrepareReportWithContact(words, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(*got) != 0 {
		t.Fatal("sent before the click")
	}
	if o := h.SendBugReport(t.Context(), draft.ID); !o.Sent {
		t.Fatalf("outcome %+v", o)
	}
	if o := h.SendBugReport(t.Context(), draft.ID); o.Sent || len(*got) != 1 {
		t.Fatalf("a second click: %+v, %d sent", o, len(*got))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte((*got)[0].body), &body); err != nil {
		t.Fatal(err)
	}
	if want := "It stops at ~/project.\nAPI_KEY=[removed]"; draft.Fields[0].Value != want || body["details"] != want {
		t.Errorf("shown %q, sent %q", draft.Fields[0].Value, body["details"])
	}
	if want := "opened ~/project\na turn failed"; draft.Fields[3].Value != want || body["report"] != want {
		t.Errorf("shown %q, sent %q", draft.Fields[3].Value, body["report"])
	}
	empty, _ := h.PrepareReportWithContact("", "")
	if o := h.SendBugReport(t.Context(), empty.ID); o.Sent || len(*got) != 1 {
		t.Errorf("an empty report: %+v", o)
	}
}

// A trace in use belongs to a Marshal that is still running.
func TestRunningMarshalIsNoCrash(t *testing.T) {
	choice := ""
	h, n, _ := connected(t, &choice)
	stop, err := h.WatchCrashes()
	if err != nil {
		t.Fatal(err)
	}
	traces := func() int {
		entries, _ := os.ReadDir(n.Folder)
		return len(entries)
	}
	if q, o := h.Crashed(t.Context()); q != nil || o != nil || traces() != 1 {
		t.Errorf("question %+v, outcome %+v, %d files", q, o, traces())
	}
	stop()
	if traces() != 0 {
		t.Error("the trace stays after a good end")
	}
}

func TestFirstUse(t *testing.T) {
	choice := ""
	h, _, _ := connected(t, &choice)
	folder := t.TempDir()
	for _, c := range h.FirstUse(t.Context(), folder)[1:] {
		if !c.Ready || c.Button != nil {
			t.Errorf("%+v", c)
		}
	}
	if c := h.FirstUse(t.Context(), filepath.Join(folder, "gone"))[1]; c.Ready || c.Sentence == "" || c.Button == nil || c.Button.Web != "" || c.Button.Step != "choose-folder" {
		t.Errorf("%+v", c)
	}
}

func TestEveryMissingEngineHasItsButton(t *testing.T) {
	choice := ""
	h, _, _ := connected(t, &choice)
	h.engines = func(context.Context) []Engine {
		return []Engine{{Name: "Claude Code"}, {Name: "Codex", Found: true}, {Name: "Antigravity"}, {Name: "Another"}}
	}
	c := h.FirstUse(t.Context(), t.TempDir())[2]
	t.Log(c.Sentence)
	if c.Ready || c.Button != nil {
		t.Errorf("%+v", c)
	}
	var got []string
	for _, w := range c.Ways {
		line := w.Name + ": " + w.Sentence
		if w.Button != nil {
			line += " [" + w.Button.Label + "] " + w.Button.Web
		}
		got = append(got, line)
	}
	want := []string{
		"Codex: Installed, but not signed in. One engine is enough. [Sign in to Codex] https://developers.openai.com/codex/auth",
		"Claude Code: Not installed on this computer. One engine is enough. [Get Claude Code] https://code.claude.com/docs/en/setup",
		"Antigravity: Not installed on this computer. One engine is enough. [Get Antigravity] https://antigravity.google/download",
		"Another: Not installed on this computer. One engine is enough.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s", strings.Join(got, "\n"))
	}
	h.engines = func(context.Context) []Engine { return nil }
	if c := h.FirstUse(t.Context(), t.TempDir())[2]; c.Ready || c.Sentence == "" || c.Button != nil {
		t.Errorf("without any engine: %+v", c)
	}
}
