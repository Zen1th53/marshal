package shell

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIncompleteBrowserRecord(t *testing.T) {
	data, _ := json.Marshal(kept{Port: 1234, Keys: []string{hashed("example")}})
	for i := 0; i < len(data); i++ {
		s := &Server{number: 2345, site: Site{Door: Door{
			Kept: func() ([]byte, error) { return data[:i], nil },
			Keep: func([]byte) error { t.Fatal("overwrote damaged record", i); return nil },
		}}}
		if warning := s.remember(); !strings.Contains(warning, "left unchanged") {
			t.Fatal("no warning", i)
		}
	}
}

type interrupted struct {
	io.Reader
	finish func()
}

func (r interrupted) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err == io.EOF {
		r.finish()
	}
	return n, err
}

func TestSignedOutDuringWrite(t *testing.T) {
	const base = "http://127.0.0.1:1234"
	for _, route := range []string{"/api/conversation", "/api/conversation/provider", "/api/do", "/api/conversation/file?conversation=a&request=b"} {
		s := &Server{token: "old", port: "1234"}
		q := httptest.NewRequest("POST", base+route, interrupted{strings.NewReader("{}"), func() { s.token = "" }})
		q.Header.Set("Origin", base)
		q.Header.Set("Authorization", "Bearer old")
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.serve(w, q)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s carried out after sign-out", route)
		}
	}
}

func TestInterruptedBodies(t *testing.T) {
	body := []byte("O‘zbekcha Ўзбекча Русский 🙂\x01")
	for _, route := range []string{"/api/act", "/api/conversation", "/api/conversation/provider", "/api/do", "/api/conversation/file"} {
		for i := range body {
			q := httptest.NewRequest("POST", "http://localhost:1234"+route, io.MultiReader(bytes.NewReader(body[:i]), broken{}))
			q.Header.Set("Origin", "http://localhost:1234")
			q.Header.Set("Authorization", "Bearer own")
			q.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s := &Server{token: "own", port: "1234"}
			s.serve(w, q)
			var reply Reply
			if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Text != "The request could not be read." {
				t.Fatal(route, i, w.Code)
			}
		}
	}
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, errors.New("interrupted") }

func TestRefusingBrowserStore(t *testing.T) {
	s := &Server{number: 1234, site: Site{Door: Door{Keep: func([]byte) error { return errors.New("disk") }}}}
	if got := s.remember(); !strings.Contains(got, "could not save") || strings.Contains(got, "disk") {
		t.Fatal(got)
	}
}

func TestBodyLimits(t *testing.T) {
	for _, route := range []string{"/api/conversation", "/api/conversation/provider", "/api/do", "/api/act"} {
		for _, data := range []string{strings.Repeat("a", maxTalkBody+1), "\xff"} {
			q := httptest.NewRequest("POST", "http://localhost:1234"+route, strings.NewReader(data))
			q.Header.Set("Origin", "http://localhost:1234")
			q.Header.Set("Authorization", "Bearer own")
			q.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s := &Server{token: "own", port: "1234"}
			s.serve(w, q)
			if len(data) == 1 && w.Code != 400 || len(data) > maxTalkBody && w.Code != 413 {
				t.Error(route, w.Code)
			}
		}
	}
}

func TestInterruptedCopy(t *testing.T) {
	for _, lost := range []bool{true, false} {
		s := &Server{token: "own", port: "1234"}
		s.site.Take = func(from io.Reader) any {
			if _, err := io.ReadAll(from); err == nil {
				t.Error("received an incomplete or revoked copy")
			} else if err.Error() == "interrupted" {
				t.Error("raw read error reached the page")
			}
			return Reply{Status: "refused"}
		}
		var source io.Reader = io.MultiReader(strings.NewReader("part"), broken{})
		if lost {
			source = interrupted{strings.NewReader("copy"), func() { s.token = "" }}
		}
		q := httptest.NewRequest("POST", "http://localhost:1234/api/copies", source)
		q.Header.Set("Origin", "http://localhost:1234")
		q.Header.Set("Authorization", "Bearer own")
		w := httptest.NewRecorder()
		s.serve(w, q)
		if lost && w.Code != 401 {
			t.Error("session expired during copy", w.Code)
		}
	}
}

func TestUnavailableAddress(t *testing.T) {
	s, err := Start(0, Site{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if other, err := Start(s.number, Site{}); err == nil {
		other.Close()
		t.Fatal("same address opened twice")
	} else if strings.Contains(err.Error(), "tcp") || !strings.Contains(err.Error(), "in use") {
		t.Fatal(err)
	}
}
