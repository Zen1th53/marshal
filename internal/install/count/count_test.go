package count_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/install/count"
)

type cloud struct {
	t *testing.T
	sync.Mutex
	drop     bool
	known    string
	requests []string
}

func (s *cloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	s.requests = append(s.requests, string(raw))
	media, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || parseErr != nil || media != "application/json" || r.Method != "POST" {
		s.t.Error("invalid request")
		w.WriteHeader(400)
		return
	}
	valid := func(m map[string]string) bool {
		match := func(pattern, key string) bool { return regexp.MustCompile(pattern).MatchString(m[key]) }
		for _, bad := range []string{"..", "-----", "password", "secret", "token", "apikey", "authorization"} {
			if strings.Contains(strings.ToLower(m["client_version"]), bad) {
				return false
			}
		}
		return match(`^inst-[0-9a-f]{16,64}$`, "installation_id") &&
			match(`^\d{1,4}\.\d{1,4}\.\d{1,4}(?:[-+][A-Za-z0-9.-]{1,32})?$`, "client_version") &&
			match(`^(linux|darwin|windows)$`, "os") &&
			match(`^(amd64|arm64|386|arm)$`, "arch")
	}
	switch r.URL.RequestURI() {
	case "/v1/installations/register":
		var m map[string]string
		err = json.Unmarshal(raw, &m)
		key, e := base64.RawURLEncoding.DecodeString(m["public_key"])
		if err != nil || !valid(m) || len(m) != 5 || e != nil || len(key) != 32 {
			s.t.Error("bad registration")
			w.WriteHeader(400)
			return
		}
		s.known = m["installation_id"]
		fmt.Fprintf(w, `{"installation_id":%q,"registered_at":"2026-12-27T00:00:00Z"}`, s.known)
	case "/v1/telemetry/events":
		var batch []map[string]string
		if json.Unmarshal(raw, &batch) != nil || len(batch) != 1 {
			s.t.Error("expected one event")
			w.WriteHeader(400)
			return
		}
		m := batch[0]
		if !valid(m) || len(m) != 5 || m["kind"] != "app_start" && m["kind"] != "telemetry_opt_out" {
			s.t.Error("invalid or extra event fields")
			io.WriteString(w, `{"accepted":0,"submitted":1}`)
			return
		}
		if s.known != m["installation_id"] {
			w.WriteHeader(404)
			io.WriteString(w, `{"code":"unknown_installation","message":"unknown installation"}`)
			return
		}
		if m["client_version"] != "1.1.1" || m["os"] != runtime.GOOS || m["arch"] != runtime.GOARCH {
			s.t.Error("wrong build or platform")
		}
		if s.drop {
			s.drop = false
			io.WriteString(w, `{"accepted":0,"submitted":1}`)
			return
		}
		io.WriteString(w, `{"accepted":1,"submitted":1}`)
	default:
		s.t.Error("unexpected route")
		w.WriteHeader(404)
	}
}

func (s *cloud) bodies() []string {
	s.Lock()
	defer s.Unlock()
	return append([]string(nil), s.requests...)
}

func TestDailyCount(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	cloud := &cloud{t: t}
	server := httptest.NewServer(cloud)
	defer server.Close()
	now := time.Now()
	c := count.Counter{Folder: t.TempDir(), Address: server.URL, Enabled: func() bool { return true }, Version: "v1.1.1", Now: func() time.Time { return now }}
	ctx := context.Background()
	c.Start(ctx)
	registration, event := c.Preview()
	if len(cloud.bodies()) != 0 {
		t.Fatal("sent before Yes")
	}
	if err := c.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { c.Start(ctx) })
	}
	wg.Wait()
	got := cloud.bodies()
	if len(got) != 2 || got[0] != registration || got[1] != event || !strings.Contains(event, "app_start") {
		t.Fatalf("expected previewed registration and start, got %v", got)
	}
	now = now.Add(24 * time.Hour)
	c.Start(ctx)
	if got = cloud.bodies(); len(got) != 3 || got[2] != event {
		t.Fatalf("expected another start, got %v", got)
	}
}

func TestCountSwitches(t *testing.T) {
	cloud := &cloud{t: t}
	server := httptest.NewServer(cloud)
	defer server.Close()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	ctx := context.Background()
	enabled := true
	c := count.Counter{Folder: t.TempDir(), Address: server.URL, Enabled: func() bool { return enabled }, Version: "1.1.1", Now: time.Now}
	if err := c.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	c.Start(ctx)
	if r, e := c.Preview(); r != "" || e != "" {
		t.Fatal("off has no request to preview")
	}
	c.Address = ""
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", server.URL)
	c.Start(ctx)
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	c.Address = server.URL
	enabled = false
	c.Start(ctx)
	if len(cloud.bodies()) != 0 {
		t.Fatal("sent while disabled")
	}
	enabled = true
	c.Start(ctx)
	enabled = false
	if err := c.Set(ctx, false); err != nil {
		t.Fatal(err)
	}
	c.Start(ctx)
	got := cloud.bodies()
	if len(got) != 3 || got[2] != strings.Replace(got[1], "app_start", "telemetry_opt_out", 1) {
		t.Fatalf("expected a single withdrawal: %v", got)
	}
}

func TestMissingRegistrationRetriesAtNextStart(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	cloud := &cloud{t: t}
	server := httptest.NewServer(cloud)
	defer server.Close()
	now := time.Now()
	c := count.Counter{Folder: t.TempDir(), Address: server.URL, Enabled: func() bool { return true }, Version: "1.1.1", Now: func() time.Time { return now }}
	ctx := context.Background()
	if err := c.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	c.Start(ctx)
	cloud.Lock()
	cloud.known = ""
	cloud.Unlock()
	now = now.Add(25 * time.Hour)
	c.Start(ctx)
	if len(cloud.bodies()) != 3 {
		t.Fatal("expected just the refused event")
	}
	c.Start(ctx)
	got := cloud.bodies()
	if len(got) != 5 || got[3] != got[0] || got[4] != got[1] {
		t.Fatal("did not restore registration and resend the count")
	}
}

func TestDroppedCountRetriesWithoutRegisteringAgain(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	cloud := &cloud{t: t, drop: true}
	server := httptest.NewServer(cloud)
	defer server.Close()
	c := count.Counter{Folder: t.TempDir(), Address: server.URL, Enabled: func() bool { return true }, Version: "1.1.1", Now: time.Now}
	ctx := context.Background()
	if err := c.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	c.Start(ctx)
	c.Start(ctx)
	got := cloud.bodies()
	if len(got) != 3 || got[2] != got[1] {
		t.Fatal("dropped count was not retried")
	}
}

func TestCountIdentityStaysWithItsServer(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	first := httptest.NewServer(&cloud{t: t})
	defer first.Close()
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("sent identity to a different server") }))
	defer other.Close()
	now := time.Now()
	c := count.Counter{Folder: t.TempDir(), Address: first.URL, Enabled: func() bool { return true }, Version: "1.1.1", Now: func() time.Time { return now }}
	ctx := context.Background()
	if err := c.Set(ctx, true); err != nil {
		t.Fatal(err)
	}
	c.Start(ctx)
	now = now.Add(25 * time.Hour)
	c.Address = other.URL
	c.Start(ctx)
	if err := c.Set(ctx, false); err != nil {
		t.Fatal(err)
	}
}
