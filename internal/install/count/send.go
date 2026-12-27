package count

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var release = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
var installation = regexp.MustCompile(`^inst-[0-9a-f]{32}$`)

type fields struct {
	ID      string `json:"installation_id"`
	Version string `json:"client_version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

func (c Counter) bodies(s *state, save func() error, kind string) (string, string) {
	version := strings.TrimPrefix(c.Version, "v")
	if !release.MatchString(version) {
		return "", ""
	}
	// A different build may point to a different service. Never send an
	// existing identifier there, even to withdraw permission.
	origin := strings.TrimSuffix(c.Address, "/")
	if s.ID != "" && s.Origin != origin {
		return "", ""
	}
	if s.ID == "" {
		s.Origin = origin
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", ""
		}
		var id [16]byte
		rand.Read(id[:])
		s.ID = "inst-" + hex.EncodeToString(id[:])
		s.PublicKey = base64.RawURLEncoding.EncodeToString(pub)
		if save() != nil {
			return "", ""
		}
	}
	key, err := base64.RawURLEncoding.DecodeString(s.PublicKey)
	if !installation.MatchString(s.ID) || err != nil || len(key) != ed25519.PublicKeySize {
		return "", ""
	}
	f := fields{s.ID, version, runtime.GOOS, runtime.GOARCH}
	var registration []byte
	if !s.Registered {
		registration, _ = json.Marshal(struct {
			fields
			Key string `json:"public_key"`
		}{f, s.PublicKey})
	}
	return string(registration), f.event(kind)
}

func (f fields) event(kind string) string {
	data, _ := json.Marshal([]struct {
		fields
		Kind string `json:"kind"`
	}{{f, kind}})
	return string(data)
}

func (c Counter) Preview() (registration, event string) {
	if !c.available() {
		return "", ""
	}
	c.locked(func(s *state, save func() error) error {
		registration, event = c.bodies(s, save, "app_start")
		return nil
	})
	return
}

func (c Counter) available() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		return false
	}
	switch runtime.GOARCH {
	case "amd64", "arm64", "386", "arm":
	default:
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MARSHAL_CLOUD_ENDPOINT"))) {
	case "off", "none", "disabled", "0", "false":
		return false
	}
	u, err := url.Parse(c.Address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	return u.Scheme == "https" || u.Scheme == "http" && local
}

func (c Counter) Start(ctx context.Context) {
	c.locked(func(s *state, save func() error) error {
		if s.Answer != "yes" || !c.available() || c.Enabled == nil || !c.Enabled() || c.Now().Sub(s.Last) < 24*time.Hour {
			return nil
		}
		registration, event := c.bodies(s, save, "app_start")
		if event == "" {
			return nil
		}
		if registration != "" {
			var reply struct {
				ID string `json:"installation_id"`
			}
			if c.post(ctx, "/v1/installations/register", registration, &reply) != 200 || reply.ID != s.ID {
				return nil
			}
			s.Registered = true
			if err := save(); err != nil {
				return err
			}
		}
		if !c.Enabled() {
			return nil
		}
		var reply struct{ Accepted, Submitted int }
		status := c.post(ctx, "/v1/telemetry/events", event, &reply)
		if status == http.StatusNotFound {
			s.Registered = false
			return save()
		}
		if status == 200 && reply.Accepted == 1 && reply.Submitted == 1 {
			s.Last = c.Now()
			return save()
		}
		return nil
	})
}

func (c Counter) post(ctx context.Context, path, body string, out any) int {
	if !c.available() {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(c.Address, "/")+path, strings.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(out) != nil {
		return 0
	}
	return resp.StatusCode
}
