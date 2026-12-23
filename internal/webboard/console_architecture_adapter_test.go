package webboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

type adapterResponse struct {
	Code int             `json:"code"`
	Body json.RawMessage `json:"body"`
}

// Drive the Console architecture adapter with frames encoded by the real
// frame path and with the architecture endpoint's own replies (live,
// historical, nothing accepted, unavailable, expired). The data goes over
// stdin so no Board material reaches the test log.
func TestConsoleArchitectureAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	accepted, _, view, err := fixtureArchitecture()
	if err != nil {
		t.Fatal(err)
	}
	var records architectureworkspace.Records
	records.Seed(accepted)
	records.Revision = accepted.Revision
	live := records.Overlay(view)
	live.History = []architectureworkspace.SetRef{{Kind: "THEN", Revision: 1}}

	serve := func(s *Server, path, bearer string) adapterResponse {
		req := httptest.NewRequest("GET", "http://127.0.0.1:12345"+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		body := res.Body.Bytes()
		if !json.Valid(body) {
			body = []byte("null")
		}
		return adapterResponse{res.Code, body}
	}
	workspace := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	workspace.ConfigureArchitecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		return live, nil
	}, func(_ context.Context, kind string, revision int64) (architectureworkspace.Snapshot, error) {
		then := live
		then.History = nil
		then.ReadOnly = true
		then.Selected = &architectureworkspace.SetRef{Kind: kind, Revision: revision}
		return then, nil
	})
	pending := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	pending.ConfigureArchitecture(func(context.Context) (architectureworkspace.Snapshot, error) {
		return architectureworkspace.Snapshot{}, projectcontext.ErrReviewPending
	})
	unconfigured := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	responses := map[string]adapterResponse{
		"live":     serve(workspace, "/api/architecture", "secret"),
		"history":  serve(workspace, "/api/architecture?kind=THEN&revision=1", "secret"),
		"pending":  serve(pending, "/api/architecture", "secret"),
		"failed":   serve(unconfigured, "/api/architecture", "secret"),
		"expired":  serve(workspace, "/api/architecture", "stale"),
		"rejected": serve(workspace, "/api/architecture?kind=bad&revision=1", "secret"),
	}
	for name, want := range map[string]int{"live": 200, "history": 200, "pending": 204, "failed": 503, "expired": 401, "rejected": 400} {
		if responses[name].Code != want {
			t.Fatalf("%s: status %d, want %d", name, responses[name].Code, want)
		}
	}

	// Capabilities as the host offers them: a note per live element at the
	// workspace revision, and the accepted read-only map.
	var caps []SettingCapability
	for id, e := range records.Elements {
		if !e.Tombstone {
			caps = append(caps, SettingCapability{Op: "architecture/note.add", Target: Target{Kind: "architecture-element", ID: id}, Revision: records.Revision, Token: "note-token"})
		}
	}
	caps = append(caps, SettingCapability{Op: "team/architecture.open", Target: Target{Kind: "team", ID: "architecture"}, Revision: accepted.Revision, AttemptID: "digest", Token: "open-token"})
	frame := func(project string, console *ConsoleSettings, review *ReviewInfo, arch *vm.ArchitectureStatus, caps []SettingCapability) json.RawMessage {
		b := fixtureRunning()
		b.Top.Project = project
		f := FromBoard(b)
		f.SettingsActions = &SettingsState{ProjectID: project, Console: console, Capabilities: caps}
		f.Review, f.Architecture = review, arch
		body, err := encodeFrame(f)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	on := &ConsoleSettings{Preference: settingscatalog.ConsolePreference{Version: 1, Advanced: true}}
	off := &ConsoleSettings{Preference: settingscatalog.ConsolePreference{Version: 1}}
	frames := map[string]json.RawMessage{
		"advanced":       frame("tasklist", on, nil, &vm.ArchitectureStatus{Revision: accepted.Revision, Accepted: true}, caps),
		"simple":         frame("tasklist", off, nil, nil, caps),
		"legacy":         frame("tasklist", nil, nil, nil, caps),
		"readOnly":       frame("tasklist", on, &ReviewInfo{Key: "review", ReadOnly: true}, &vm.ArchitectureStatus{Revision: accepted.Revision, Accepted: true}, caps),
		"newAccepted":    frame("tasklist", on, nil, &vm.ArchitectureStatus{Revision: accepted.Revision + 1, Accepted: true}, caps),
		"simpleAccepted": frame("tasklist", on, nil, &vm.ArchitectureStatus{Revision: accepted.Revision, Accepted: true}, nil),
		"noCapability":   frame("tasklist", on, nil, nil, nil),
		"otherProject":   frame("other", on, nil, nil, caps),
		"acceptedFrame":  frame("tasklist", on, nil, &vm.ArchitectureStatus{Revision: accepted.Revision, Accepted: true}, caps[len(caps)-1:]),
	}
	input, err := json.Marshal(map[string]any{"responses": responses, "frames": frames, "revision": records.Revision})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-architecture-adapter.cjs")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console architecture adapter: %v\n%s", err, out)
	}
}
