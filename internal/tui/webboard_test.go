package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webBoardSeams replaces the browser opener; it returns the links opened.
func webBoardSeams(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var opened []string
	orig := webBoardOpen
	t.Cleanup(func() { webBoardOpen = orig })
	webBoardOpen = func(_ context.Context, u string) error {
		mu.Lock()
		defer mu.Unlock()
		opened = append(opened, u)
		return nil
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), opened...)
	}
}

var webLink = regexp.MustCompile(`http://127\.0\.0\.1:\d+/\?t=[A-Za-z0-9_-]{43}`)

// The browser's frame is built off the input loop with w.mu not held: a
// writer that takes w.mu without pause would deadlock a frame that took it
// twice.
func TestWebBoardFrameWithoutTheWorkspaceLock(t *testing.T) {
	w := emptyBoardWorkspace(t)
	w.endOpening()
	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			w.mu.Lock()
			w.unreadNew++
			w.mu.Unlock()
		}
	}()
	done := make(chan vm.Board, 1)
	go func() {
		var b vm.Board
		for range 100 {
			b = w.webBoardFrame()
			w.frameLines(120, 40)
		}
		done <- b
	}()
	var b vm.Board
	select {
	case b = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("a Web Board frame waited on w.mu: deadlock")
	}
	close(stop)
	writer.Wait()
	w.Close()
	if b.Screen != vm.ScreenReady || b.Now.IsZero() || b.Keys != nil {
		t.Fatalf("frame screen %q now %v keys %v", b.Screen, b.Now, b.Keys)
	}
	if _, err := json.Marshal(webboard.FromBoard(b)); err != nil {
		t.Fatal(err)
	}
}

// /marshal web starts one Web Board, opens it, answers its link, and the
// Board's Close stops it.
func TestMarshalWebServesTheBoard(t *testing.T) {
	opened := webBoardSeams(t)
	origGOOS := v2GOOS
	t.Cleanup(func() { v2GOOS = origGOOS })
	v2GOOS = "darwin" // a display: the link is opened
	w := emptyBoardWorkspace(t)
	w.endOpening()
	closed := false
	defer func() {
		if !closed {
			w.Close()
		}
	}()
	resp, err := w.marshalWeb()
	if err != nil {
		t.Fatal(err)
	}
	// With a display the browser gets the link; the footer names only the
	// address, so no screen line carries the link's secret.
	if webLink.FindString(resp) != "" || strings.Contains(resp, "?t=") || !strings.Contains(resp, "opening in your browser") {
		t.Fatalf("answer %q shows the link or does not say it opens", resp)
	}
	again, err := w.marshalWeb()
	if err != nil || webLink.FindString(again) != "" {
		t.Fatalf("a second /marshal web: %q %v", again, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(opened()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := opened()
	if len(got) != 2 || webLink.FindString(got[0]) != got[0] || webLink.FindString(got[1]) != got[1] || got[1] == got[0] {
		t.Fatalf("opened %v, want two fresh links", got)
	}
	link := got[0]
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "?t=") {
			t.Fatalf("the private link reached Activity: %q", n.Text)
		}
	}

	// The page spends the link for its own secret and sends that as a
	// bearer header; the link's secret itself opens nothing.
	u, _ := url.Parse(link)
	client := &http.Client{Timeout: 5 * time.Second}
	q, _ := http.NewRequest("GET", "http://"+u.Host+"/api/board", nil)
	q.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
	r, err := client.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the link's secret read the Board: %d", r.StatusCode)
	}
	q, _ = http.NewRequest("POST", "http://"+u.Host+"/api/session", nil)
	q.Header.Set("Origin", "http://"+u.Host)
	q.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
	r, err = client.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	var session struct {
		Session string `json:"session"`
	}
	err = json.NewDecoder(r.Body).Decode(&session)
	r.Body.Close()
	if err != nil || r.StatusCode != http.StatusOK || session.Session == "" {
		t.Fatalf("spend: %d %v", r.StatusCode, err)
	}
	if _, err := w.marshalWeb(); err != nil {
		t.Fatal(err)
	}
	for len(opened()) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := opened(); len(got) != 3 || got[2] == link {
		t.Fatalf("after the link was spent, /marshal web opened %v, want a fresh link", got)
	}
	q, _ = http.NewRequest("GET", "http://"+u.Host+"/api/board", nil)
	q.Header.Set("Authorization", "Bearer "+session.Session)
	r, err = client.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	var f webboard.Frame
	err = json.NewDecoder(r.Body).Decode(&f)
	r.Body.Close()
	if err != nil || r.StatusCode != http.StatusOK || f.V != 1 || f.Screen != "ready" {
		t.Fatalf("board: %d %v %+v", r.StatusCode, err, f)
	}

	w.Close()
	closed = true
	if conn, err := net.DialTimeout("tcp", u.Host, 200*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("the Web Board outlived the Board")
	}
	if _, err := w.marshalWeb(); err == nil {
		t.Fatal("a closed Board started a Web Board")
	}
}

// w with no task highlighted, pressed through the terminal's own key path,
// opens the Web Board and types nothing; with no display the answer is the
// link to open.
func TestWebBoardKeyWithoutDisplay(t *testing.T) {
	opened := webBoardSeams(t)
	origGOOS, origEnv := v2GOOS, v2Getenv
	t.Cleanup(func() { v2GOOS, v2Getenv = origGOOS, origEnv })
	v2GOOS, v2Getenv = "linux", func(string) string { return "" }
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.endOpening()
	w.frameLines(120, 40)
	w.handleTerminalKey(context.Background(), KeyEvent{Type: KeyRune, Rune: 'w'})
	if got := w.composer.Text(); got != "" {
		t.Fatalf("w was typed: %q", got)
	}
	w.mu.RLock()
	answer := w.answer
	w.mu.RUnlock()
	if webLink.FindString(w.ownerLinkAnswer(answer)) == "" || !strings.Contains(answer, "no display here") || webLink.FindString(answer) != "" || !strings.Contains(answer, "/marshal web copy") {
		t.Fatalf("answer %q", answer)
	}
	time.Sleep(50 * time.Millisecond)
	if len(opened()) != 0 {
		t.Fatal("a browser was opened with no display")
	}
}

// /marshal web runs through the command handler the composer and the
// palette use; with more words it is a goal, not the Web Board.
func TestMarshalWebCommand(t *testing.T) {
	webBoardSeams(t)
	w := emptyBoardWorkspace(t)
	defer w.Close()
	opensWeb := func(resp string) bool {
		return isWebLinkReply(resp) || strings.Contains(resp, "Web Board: opening in your browser")
	}
	resp, err := w.cmd.Handle(context.Background(), "/marshal web")
	if err != nil || !opensWeb(resp) {
		t.Fatalf("/marshal web: %q %v", resp, err)
	}
	resp, _ = w.cmd.Handle(context.Background(), "/marshal web app for the shop")
	if opensWeb(resp) {
		t.Fatalf("a goal starting with web opened the Web Board: %q", resp)
	}
	for _, a := range w.palette.refresh() {
		if a.ID == "web.open" {
			if a.Command != "/marshal web" || a.Title != "Open the Board in the browser" || a.Disabled {
				t.Fatalf("palette row %+v", a)
			}
			return
		}
	}
	t.Fatal("the palette has no web.open row")
}

// A browser that cannot be opened is never answered "opening": /marshal web
// reports the failed launcher, and the w key says "opening" before the
// opener runs so the failure replaces it instead of the other way round.
func TestWebBoardOpenFailureIsNotAnsweredOpening(t *testing.T) {
	origGOOS := v2GOOS
	t.Cleanup(func() { v2GOOS = origGOOS })
	v2GOOS = "darwin"
	orig := webBoardOpen
	t.Cleanup(func() { webBoardOpen = orig })
	webBoardOpen = func(context.Context, string) error { return errors.New("open browser: exit status 3") }
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.endOpening()

	resp, err := w.marshalWeb()
	if err == nil || strings.Contains(resp, "opening in your browser") || !strings.Contains(err.Error(), "could not be opened") {
		t.Fatalf("/marshal web with a failing opener: %q %v", resp, err)
	}

	w.openWebBoardKey()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.RLock()
		answer, isErr := w.answer, w.answerIsError
		w.mu.RUnlock()
		if isErr && strings.Contains(answer, "could not be opened") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("w with a failing opener never reported the failure")
}

// /marshal web copy puts a fresh one-use link on the clipboard and keeps it
// out of the answer; clipboard failure must also keep the link private.
func TestMarshalWebCopy(t *testing.T) {
	webBoardSeams(t)
	orig := webLinkCopy
	t.Cleanup(func() { webLinkCopy = orig })
	var copied string
	webLinkCopy = func(_ *Workspace, text string) (bool, error) { copied = text; return true, nil }
	note, display := webLinkNote, v2Getenv
	t.Cleanup(func() { webLinkNote, v2Getenv = note, display })
	var overSSH atomic.Bool
	v2Getenv = func(name string) string {
		if overSSH.Load() {
			return map[string]string{"SSH_TTY": "/dev/fixture"}[name]
		}
		return map[string]string{"DISPLAY": ":0"}[name]
	}
	webLinkNote = func(context.Context, string) string { return "" }
	w := emptyBoardWorkspace(t)
	defer w.Close()
	resp, err := w.cmd.Handle(context.Background(), "/marshal web copy")
	if err != nil || !strings.Contains(resp, "Copied a new Web Board link") || strings.Contains(resp, "\n") || webLink.FindString(resp) != "" {
		t.Fatalf("/marshal web copy: %q %v", resp, err)
	}
	if webLink.FindString(copied) != copied || copied == "" {
		t.Fatalf("copied %q, want the standard Web Board link", copied)
	}
	webLinkCopy = func(*Workspace, string) (bool, error) { return false, errors.New("no clipboard") }
	resp, _ = w.cmd.Handle(context.Background(), "/marshal web copy")
	if webLink.FindString(w.ownerLinkAnswer(resp)) == "" || webLink.FindString(resp) != "" || !strings.Contains(resp, "Could not reach the clipboard") {
		t.Fatalf("with no clipboard: %q", resp)
	}
	// Where opening shows the link, both answers say so, and the private link
	// still belongs to the answer.
	webLinkNote = func(context.Context, string) string { return "Fixture note." }
	resp, _ = w.cmd.Handle(context.Background(), "/marshal web copy")
	if strings.Count(resp, "\nFixture note.") != 1 || webLink.FindString(w.ownerLinkAnswer(resp)) == "" || webLink.FindString(resp) != "" {
		t.Fatalf("with no clipboard and a note: %q", resp)
	}
	webLinkCopy = func(*Workspace, string) (bool, error) { return true, nil }
	if resp, _ = w.cmd.Handle(context.Background(), "/marshal web copy"); !strings.HasSuffix(resp, "\nFixture note.") {
		t.Fatalf("with a note: %q", resp)
	}
	// Nothing opens over SSH, so there is nothing to say.
	overSSH.Store(true)
	if resp, _ = w.cmd.Handle(context.Background(), "/marshal web copy"); strings.Contains(resp, "Fixture note") {
		t.Fatalf("over SSH: %q", resp)
	}
}

// w opens the Web Board on one fresh one-use link and mints no other: the
// footer names /marshal web copy for another screen and shows no link.
// Before, w left a second, unspent link in the footer on every press, one
// that never expired. When the browser cannot be opened, the footer offers
// the unspent link in the private overlay and copies that exact link.
func TestWebBoardKeyMintsOnlyTheLinkItOpens(t *testing.T) {
	for _, fails := range []bool{false, true} {
		opened := webBoardSeams(t)
		if fails {
			webBoardOpen = func(context.Context, string) error { return errors.New("no browser") }
		}
		origGOOS := v2GOOS
		t.Cleanup(func() { v2GOOS = origGOOS })
		v2GOOS = "darwin"
		w := emptyBoardWorkspace(t)
		var mu sync.Mutex
		var minted []string
		w.UseHostBoard(func(context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			link := fmt.Sprintf("http://127.0.0.1:4242/?t=%043d", len(minted))
			minted = append(minted, link)
			return link, nil
		})
		w.endOpening()
		w.openWebBoardKey()
		answer := func() string {
			w.mu.RLock()
			defer w.mu.RUnlock()
			return w.answer
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && (!fails && len(opened()) == 0 || fails && !strings.Contains(answer(), "could not be opened")) {
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		n := len(minted)
		mu.Unlock()
		if n != 1 {
			t.Fatalf("fails=%v: w minted %d links, want 1", fails, n)
		}
		got := answer()
		switch {
		case !fails && (strings.Contains(got, "?t=") || !strings.Contains(got, "/marshal web copy")):
			t.Fatalf("footer %q: want no link and a pointer to /marshal web copy", got)
		case fails && (strings.Contains(got, minted[0]) || !strings.Contains(got, "/marshal web copy")):
			t.Fatal("failed open must offer private copying")
		}
		if fails {
			old := webLinkCopy
			t.Cleanup(func() { webLinkCopy = old })
			var copied string
			webLinkCopy = func(_ *Workspace, link string) (bool, error) { copied = link; return true, nil }
			w.frameLines(120, 30)
			if !strings.Contains(w.ownerLinkAnswer(got), minted[0]) || !w.handleBoardAnswerKey(KeyEvent{Type: KeyRune, Rune: 'c'}) || copied != minted[0] {
				t.Fatal("failed opener lost its unspent link")
			}
		}
		// Activity can name the link, but never its token.
		_, token, _ := strings.Cut(minted[0], "?t=")
		masked := false
		for _, note := range w.noteList() {
			masked = masked || strings.Contains(note.Text, "?t=…")
			if strings.Contains(note.Text, token) {
				t.Fatalf("the private link reached Activity: %q", note.Text)
			}
		}
		if fails && !masked {
			t.Fatal("no masked link in the failed-open receipt")
		}
		w.Close()
	}
}

func TestPrivateBoardLinkOnlyInOwnerOverlay(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.endOpening()
	w.frameLines(80, 25)
	link := "http://127.0.0.1:12345/?t=" + strings.Repeat("X", 43) + "#architecture"
	reply := w.webLinkReply(link, "No display.")
	w.recordCommandResult("/marshal web", reply, nil)
	for _, width := range []int{30, 48, 120} {
		lines, _, _ := w.frameLinesFull(width, 25)
		if strings.Contains(reply+w.GetUIState().LastOutput, "XXXX") || !strings.Contains(w.ownerLinkAnswer(reply), link) || !strings.Contains(strings.Join(lines, ""), "XXXX") {
			t.Fatal("private link must appear only in the owner overlay")
		}
	}
	old := webLinkCopy
	t.Cleanup(func() { webLinkCopy = old })
	var copied string
	webLinkCopy = func(_ *Workspace, text string) (bool, error) { copied = text; return false, errors.New("no clipboard") }
	if !w.handleBoardAnswerKey(KeyEvent{Type: KeyRune, Rune: 'c'}) || copied != link || !strings.Contains(w.ownerLinkAnswer(w.boardAnswerText()), link) {
		t.Fatal("failed copy lost private link")
	}
	copied = ""
	webLinkCopy = func(_ *Workspace, text string) (bool, error) { copied = text; return true, nil }
	if !w.handleBoardAnswerKey(KeyEvent{Type: KeyRune, Rune: 'c'}) || copied != link {
		t.Fatal("copy did not preserve the private link")
	}
}

func TestWebEvidenceRetainedHandInAttempt(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "retained-evidence")
	const id = "RUN-retained"
	run := marshal.Run{State: marshal.Reviewing, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{
		{PlanTaskID: "a", State: marshal.HandedIn, EvidenceAttemptBase: 3},
		{PlanTaskID: "b", State: marshal.HandedIn, EvidenceAttemptBase: 3},
	}}
	s, _ := seedMarshalRunForReceiptTest(t, w, id, run)
	for attempt, result := range map[int]string{4: "older", 7: "latest"} {
		if _, err := w.store.SetMarshalHandIn(t.Context(), id, "a", attempt, marshal.HandIn{ResultCommit: result}); err != nil {
			t.Fatal(err)
		}
	}
	// A hand-in from before the task's current evidence window cannot identify it.
	if _, err := w.store.SetMarshalHandIn(t.Context(), id, "b", 3, marshal.HandIn{ResultCommit: "prior"}); err != nil {
		t.Fatal(err)
	}
	got := w.webTaskEvidence(t.Context(), s, id, run, id+"/")
	if len(got) != 2 || got[0].Task != id+"/a" || got[0].HandInAttempt != 7 || got[0].Result != "latest" ||
		got[1].HandInAttempt != 0 || got[1].Result != "" {
		t.Fatalf("retained evidence = %+v", got)
	}
}

func TestWebEvidenceSkippedExit(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "skipped-evidence")
	const id = "RUN-skip"
	run := marshal.Run{State: marshal.Reviewing, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.HandedIn, ResultCommit: "commit"}}}
	s, _ := seedMarshalRunForReceiptTest(t, w, id, run)
	h := marshal.HandIn{ResultCommit: "commit", CheckResults: []marshal.CheckResult{{Command: "browser", Passed: true}}, RuntimeObserved: []marshal.CommandRecord{{Command: "browser", Output: "OK (skipped=1)"}}}
	if _, err := w.store.SetMarshalHandIn(t.Context(), id, "a", 1, h); err != nil {
		t.Fatal(err)
	}
	evidence := w.webTaskEvidence(t.Context(), s, id, run, "")
	if len(evidence) != 1 || len(evidence[0].Checks) == 0 || evidence[0].Checks[0] != "browser — not run" {
		t.Fatalf("%+v", evidence)
	}
}

func TestRemoteBoardLinkWithoutClipboard(t *testing.T) {
	displaySeams(t, "darwin", map[string]string{"SSH_CONNECTION": "remote"})
	w := emptyBoardWorkspace(t)
	defer w.Close()
	link := "http://127.0.0.1:4242/?t=" + strings.Repeat("Z", 43) + "#settings/report"
	reply, err := w.presentWebBoardLink(t.Context(), link)
	if err != nil || !strings.Contains(w.ownerLinkAnswer(reply), link) || strings.Contains(reply, "ZZZ") {
		t.Fatal("remote owner lost private report destination")
	}
}

func TestDelayedBrowserFailurePreservesReportAnswer(t *testing.T) {
	displaySeams(t, "darwin", map[string]string{"MARSHAL_WEB_OPEN": "1"})
	oldOpen, oldCopy := webBoardOpen, webLinkCopy
	defer func() { webBoardOpen, webLinkCopy = oldOpen, oldCopy }()
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.endOpening()
	w.frameLines(120, 30)
	base := "http://127.0.0.1:4242/?t="
	general, report := base+strings.Repeat("G", 43), base+strings.Repeat("R", 43)+"#settings/report/example"
	w.UseHostBoard(func(context.Context) (string, error) { return general, nil })
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	webBoardOpen = func(context.Context, string) error { close(started); <-release; return errors.New("no browser") }
	go func() { defer close(done); w.autoStartWebBoard(t.Context()) }()
	select {
	case <-started:
	case <-done:
		t.Fatal("browser did not start")
	}
	w.recordCommandResult("/report", w.webLinkReply(report, "Your browser could not be opened."), nil)
	close(release)
	<-done
	lines, _, _ := w.frameLinesFull(120, 30)
	if !strings.Contains(strings.Join(lines, ""), report) {
		t.Error("report overlay lost its private destination")
	}
	if strings.Contains(w.GetUIState().LastOutput, "RRRR") || strings.Contains(w.GetUIState().LastOutput, "GGGG") {
		t.Error("private destination reached shared output")
	}
	var copied string
	webLinkCopy = func(_ *Workspace, link string) (bool, error) { copied = link; return true, nil }
	if !w.handleBoardAnswerKey(KeyEvent{Type: KeyRune, Rune: 'c'}) || copied != report {
		t.Error("c did not copy the report destination")
	}
}

// displaySeams sets the platform and environment the display check reads.
func displaySeams(t *testing.T, goos string, env map[string]string) {
	t.Helper()
	origOS, origEnv := v2GOOS, v2Getenv
	t.Cleanup(func() { v2GOOS, v2Getenv = origOS, origEnv })
	v2GOOS = goos
	v2Getenv = func(k string) string { return env[k] }
}
