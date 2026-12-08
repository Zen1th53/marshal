package cloud

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientRefusesInsecureEndpoint(t *testing.T) {
	for _, endpoint := range []string{
		"http://marshal.blackhat.uz",
		"http://example.com:8788",
		"ftp://marshal.blackhat.uz",
	} {
		if _, err := NewClient(endpoint, "1.0.0"); !errors.Is(err, ErrInsecureEndpoint) {
			t.Fatalf("endpoint %q was accepted: %v", endpoint, err)
		}
	}
	// Loopback over HTTP is allowed so the server can be exercised locally.
	for _, endpoint := range []string{"http://127.0.0.1:8788", "http://localhost:8788"} {
		if _, err := NewClient(endpoint, "1.0.0"); err != nil {
			t.Fatalf("loopback endpoint %q was refused: %v", endpoint, err)
		}
	}
	if _, err := NewClient("https://marshal.blackhat.uz", "1.0.0"); err != nil {
		t.Fatalf("https endpoint was refused: %v", err)
	}
}

func TestRefusalCarriesTheServerReason(t *testing.T) {
	for name, body := range map[string]string{
		"with a reason":    `{"code":"denied","message":"request denied"}`,
		"without a reason": `not json`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(body))
		}))
		client, err := NewClient(server.URL, "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		err = client.post(context.Background(), "/v1/telemetry/events", nil, nil)
		server.Close()
		if !errors.Is(err, ErrRefused) {
			t.Fatalf("%s: want ErrRefused, got %v", name, err)
		}
		hasReason := strings.Contains(err.Error(), "denied: request denied")
		if hasReason != (name == "with a reason") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
