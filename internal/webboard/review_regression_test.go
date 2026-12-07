package webboard

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

type offlineListener struct{ net.Listener }

func (offlineListener) Close() error { return nil }

func newOfflineSettingsHarness(t *testing.T) settingsHarness {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(t.Context(), model.Project{ID: "project", Repository: "repo", DefaultBranch: "main", PackVersion: "v1"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	close(done)
	s := &Server{
		addr: "127.0.0.1:12345", port: "12345", token: "fixture",
		source: func() vm.Board { return vm.Board{} },
		sink:   func(context.Context, Action) Result { return Result{} },
		ctx:    ctx, cancel: cancel, done: done, http: &http.Server{}, listener: offlineListener{},
		spent: map[string]bool{},
	}
	t.Cleanup(s.Close)
	if err := s.ConfigureSettings(SettingsConfig{Store: st, Source: func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{{
			Op: "settings/set", Target: Target{"setting", "rework-limit"},
		}}}
	}}); err != nil {
		t.Fatal(err)
	}
	return settingsHarness{s, st}
}

func TestSettingsReadDoesNotBlockCloseOrActAdmission(t *testing.T) {
	h := newOfflineSettingsHarness(t)
	c := h.s.settings.Load()
	source := c.Source
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	req := h.command("00112233445566778899aabbccddeeff")
	req.Preview = true
	c.Source = func() SettingsState {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		return source()
	}
	requestDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { requestDone <- h.send(req, "http://"+h.s.addr) }()
	<-entered
	h.s.ConfigureLimitsRefresh(func() []app.LimitRefresh { return nil })
	q := httptest.NewRequest("POST", "http://"+h.s.addr+"/api/act", bytes.NewBufferString(`{"action":"refresh-limits"}`))
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	q.Header.Set("Origin", "http://"+h.s.addr)
	q.Header.Set("Content-Type", "application/json")
	refresh := httptest.NewRecorder()
	refreshed := make(chan struct{})
	go func() { defer close(refreshed); h.s.Handler().ServeHTTP(refresh, q) }()
	select {
	case <-refreshed:
		if refresh.Code != http.StatusOK {
			t.Fatalf("refresh could not get admission: %d", refresh.Code)
		}
	case <-time.After(400 * time.Millisecond):
		t.Fatal("blocked settings read held action admission")
	}
	closed := make(chan struct{})
	go func() { h.s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(400 * time.Millisecond):
		t.Fatal("server Close waited for settings admission")
	}
	unblock()
	if w := <-requestDone; w.Code == http.StatusOK {
		t.Fatal("settings action was admitted after shutdown")
	}
}

func TestWebBoardCloseDoesNotLeaveADetachedWaiter(t *testing.T) {
	h := newOfflineSettingsHarness(t)
	read := h.s.settingsRead
	entered, release := make(chan struct{}), make(chan struct{})
	read.config.Source = func() SettingsState {
		close(entered)
		<-release
		return SettingsState{}
	}
	defer close(release)
	go h.s.frame(context.Background())
	<-entered
	h.s.Close()
	stack := make([]byte, 1<<20)
	stack = stack[:runtime.Stack(stack, true)]
	for _, goroutine := range bytes.Split(stack, []byte("\n\n")) {
		if bytes.Contains(goroutine, []byte("sync.(*WaitGroup).Wait")) &&
			bytes.Contains(goroutine, []byte("webboard.(*Server).Close")) {
			t.Fatalf("Close left a goroutine waiting for blocked settings:\n%s", goroutine)
		}
	}
}

type pausedActionBody struct {
	io.Reader
	entered, resume chan struct{}
}

func (b *pausedActionBody) Read(p []byte) (int, error) {
	if b.entered != nil {
		close(b.entered)
		b.entered = nil
		<-b.resume
	}
	return b.Reader.Read(p)
}

func TestLimitsRefreshRechecksRevokedBearerAfterBodyRead(t *testing.T) {
	s := newOfflineSettingsHarness(t).s
	queued := false
	s.ConfigureLimitsRefresh(func() []app.LimitRefresh { queued = true; return nil })
	origin := "http://" + s.addr
	entered, resume := make(chan struct{}), make(chan struct{})
	body := &pausedActionBody{Reader: bytes.NewBufferString(`{"action":"refresh-limits"}`), entered: entered, resume: resume}
	req := httptest.NewRequest("POST", origin+"/api/act", body)
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); s.Handler().ServeHTTP(w, req) }()
	<-entered
	session := httptest.NewRequest("POST", origin+"/api/session", nil)
	session.Header.Set("Origin", origin)
	session.Header.Set("Authorization", "Bearer used-link")
	s.tokenMu.Lock()
	s.spent["used-link"] = true
	s.tokenMu.Unlock()
	s.Handler().ServeHTTP(httptest.NewRecorder(), session)
	close(resume)
	<-done
	if queued || w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked bearer: queued=%v, status=%d", queued, w.Code)
	}
}
