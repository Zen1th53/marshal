package cloud

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	// ErrUnreachable marks a Cloud that could not be contacted. It is
	// deliberately distinct from a refusal: one means try again, the other
	// means the answer is no.
	ErrUnreachable = errors.New("cloud: unreachable")
	// ErrRefused marks a Cloud that answered and said no.
	ErrRefused             = errors.New("cloud: refused")
	ErrRateLimited         = errors.New("cloud: registration rate limited")
	ErrUnknownInstallation = errors.New("cloud: unknown installation")
	// ErrInsecureEndpoint marks an endpoint that is not HTTPS.
	ErrInsecureEndpoint = errors.New("cloud: endpoint must be https")
)

// requestTimeout bounds every Cloud call.
const requestTimeout = 10 * time.Second

// RefusalError records a structured rejection from the Community Cloud.
type RefusalError struct {
	StatusCode int
	Code       string
	Message    string
	Err        error
}

func (e *RefusalError) Error() string {
	base := "cloud: refused"
	if e.Err != nil {
		base = e.Err.Error()
	}
	if e.Code != "" {
		return fmt.Sprintf("%s: server returned %d (%s: %s)", base, e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: server returned %d", base, e.StatusCode)
}

func (e *RefusalError) Unwrap() error {
	return e.Err
}

// Client talks to the Community Cloud.
//
// It holds no authorization state of its own; that belongs to the Gate. This
// separation is what keeps "what the server said" and "what we are allowed to
// do" from drifting into the same mutable object.
type Client struct {
	endpoint       string
	http           *http.Client
	version        string
	store          *Store
	registrationMu sync.Mutex
}

// Endpoint is the normalized identity used for request-state isolation.
func (c *Client) Endpoint() string {
	if c == nil {
		return ""
	}
	return c.endpoint
}

// NewClient builds a Cloud client for an endpoint.
//
// Plain HTTP is refused rather than warned about. The lease is signed, so an
// eavesdropper cannot forge one, but they could observe an installation
// identifier over cleartext, and the telemetry rules exist precisely so that
// MARSHAL does not leak information about who is using it.
func NewClient(endpoint, clientVersion string) (*Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInsecureEndpoint, err)
	}
	// Loopback is allowed over HTTP so the server can be exercised locally
	// without a certificate. Nothing else is.
	if parsed.Scheme != "https" && !isLoopbackHost(parsed.Hostname()) {
		return nil, fmt.Errorf("%w: got %q", ErrInsecureEndpoint, parsed.Scheme)
	}
	var transport http.RoundTripper = &http.Transport{
		// A machine that reaches the internet only through HTTP(S)_PROXY
		// reaches the Cloud the same way; loopback is never proxied.
		Proxy: http.ProxyFromEnvironment,
		// TLS 1.2 is the floor. An impersonating endpoint that can only
		// negotiate something older is refused rather than trusted.
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConnsPerHost: 2,
	}
	// A test binary or development build never reaches the production
	// Community Cloud, even when handed its address directly. Tests that
	// exercise the shipped endpoint replace the transport with a fake.
	if IsProductionEndpoint(endpoint) && (testing.Testing() || !productionAllowed()) {
		transport = refuseTransport{}
	}
	return &Client{
		endpoint: strings.TrimRight(parsed.String(), "/"),
		version:  clientVersion,
		http: &http.Client{
			Timeout:   requestTimeout,
			Transport: transport,
			// A redirect is never followed: the signed body and the
			// installation ID go only to the configured endpoint, not to
			// wherever a captive portal or a moved site points.
			CheckRedirect: noRedirects,
		},
	}, nil
}

func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// post sends a JSON request and decodes a JSON response.
//
// It distinguishes three outcomes deliberately: transport failure, a refusal
// from the server, and success.
func (c *Client) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrRefused, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MARSHAL-Client-Version", c.version)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound && path == "/v1/telemetry/events":
		return fmt.Errorf("%w: server returned 404", ErrUnknownInstallation)
	case registrationRateLimited(path, resp.StatusCode):
		return fmt.Errorf("%w: server returned 429; try again later", ErrRateLimited)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		// The redirect was not followed. Something between here and the
		// Cloud answered instead of it, which is an outage, not a refusal.
		return fmt.Errorf("%w: server answered with redirect %d", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode >= 500:
		// Treat a server error as an outage.
		return fmt.Errorf("%w: server returned %d", ErrUnreachable, resp.StatusCode)
	default:
		var reason struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&reason); err == nil && reason.Code != "" {
			return &RefusalError{
				StatusCode: resp.StatusCode,
				Code:       reason.Code,
				Message:    reason.Message,
				Err:        ErrRefused,
			}
		}
		return &RefusalError{
			StatusCode: resp.StatusCode,
			Err:        ErrRefused,
		}
	}
	if path == "/v1/telemetry/events" && resp.StatusCode == http.StatusOK {
		// Older or compatibility telemetry endpoints may answer 200 with
		// {"unknown_installation": true} instead of 404 when the installation
		// row is missing on the server.
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if readErr == nil && len(raw) > 0 {
			var ack struct {
				UnknownInstallation bool `json:"unknown_installation"`
			}
			if json.Unmarshal(raw, &ack) == nil && ack.UnknownInstallation {
				return fmt.Errorf("%w: server reported unknown installation", ErrUnknownInstallation)
			}
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: malformed response: %s", ErrRefused, err)
		}
		return nil
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: malformed response: %s", ErrRefused, err)
	}
	return nil
}
