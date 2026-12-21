package webboard

import (
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestConsoleArchitecture(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-architecture.cjs").CombinedOutput(); err != nil {
		t.Fatalf("Console architecture: %v\n%s", err, out)
	}
}

func TestConsoleArchitecturePrivateHandoff(t *testing.T) {
	s := startTest(t, nil)
	link, err := s.Link()
	if err != nil {
		t.Fatal(err)
	}
	_, key, ok := strings.Cut(link, "?t=")
	if !ok || key == "" || !s.LinkUnspent(link) {
		t.Fatal("expected a fresh one-use link")
	}
	const fragment = "#architecture/r=cHJpdmF0ZQ"
	text := "Open " + link + fragment
	check := func(surface string, body []byte) {
		t.Helper()
		if len(body) == 0 || strings.Contains(string(body), key) || strings.Contains(string(body), fragment) {
			t.Errorf("%s missing or exposed the handoff", surface)
		}
	}

	board := fixtureRunning()
	board.Activity[0].Text = text
	board.Activity[0].Detail = text
	frame := FromBoard(board)
	activity, err := json.Marshal(frame.Activity)
	if err != nil {
		t.Fatal(err)
	}
	check("activity", activity)
	body, err := encodeFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	check("frame", body)

	// Exercise the real admission and receipt paths with private input.
	st := freshSettingsStore(t)
	payload, err := json.Marshal(SettingPayload{Text: text})
	if err != nil {
		t.Fatal(err)
	}
	intent := store.WebIntent{ProjectID: "project", Owner: "owner", Session: "board",
		RequestID: "00112233445566778899aabbccddeeff", Digest: "digest",
		Op: "architecture/note.add", Key: "component", Value: string(payload)}
	if _, err := st.AdmitWebSetting(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	receipt, err := st.WebReceipt(t.Context(), intent.ProjectID, intent.Owner, intent.RequestID, intent.Digest)
	if err != nil || receipt.Status != "queued" {
		t.Fatal("missing queued receipt")
	}
	response := httptest.NewRecorder()
	(&SettingsConfig{}).writeReceipt(response, receipt)
	check("receipt", response.Body.Bytes())
	report, _ := bugreport.Rescrub([]byte(text), bugreport.AnonymiserInput{}, nil)
	check("report", report)
}
