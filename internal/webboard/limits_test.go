package webboard

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// The Team page's Refresh limits reaches the limit readers behind the same
// bearer, Origin and fetch-site checks as every action, needs no token, and
// never reaches the action sink.
func TestRefreshLimitsAction(t *testing.T) {
	s, _, log := startActing(t, fixturePaused())
	body := []byte(`{"action":"refresh-limits"}`)
	if r, res := post(t, s, body, nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("unconfigured refresh: %d %+v", r.StatusCode, res)
	}
	var asked atomic.Int64
	s.ConfigureLimitsRefresh(func() { asked.Add(1) })
	for _, c := range []struct {
		name   string
		body   []byte
		header func(http.Header)
		want   int
	}{
		{"no bearer", body, func(h http.Header) { h.Del("Authorization") }, http.StatusUnauthorized},
		{"foreign Origin", body, func(h http.Header) { h.Set("Origin", "http://127.0.0.1:1") }, http.StatusForbidden},
		{"cross-site fetch", body, func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden},
		{"extra field", []byte(`{"action":"refresh-limits","text":"codex"}`), nil, http.StatusBadRequest},
	} {
		if r, res := post(t, s, c.body, c.header); r.StatusCode != c.want {
			t.Errorf("%s: %d, want %d (%+v)", c.name, r.StatusCode, c.want, res)
		}
	}
	if asked.Load() != 0 {
		t.Fatalf("a refused refresh reached the readers %d times", asked.Load())
	}
	r, res := post(t, s, body, nil)
	if r.StatusCode != http.StatusOK || res.Status != "done" || !strings.Contains(res.Text, "limits") || asked.Load() != 1 {
		t.Fatalf("refresh: %d %+v, asked %d", r.StatusCode, res, asked.Load())
	}
	if got := log.taken(); len(got) != 0 {
		t.Fatalf("a limits refresh reached the action sink: %+v", got)
	}
}
