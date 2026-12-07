package cloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CrashReportPath is where an automatic crash report is posted.
const CrashReportPath = "/v1/crash-reports"

// maxCrashReportBytes mirrors the payload contract's 16 KiB limit, so an
// oversized body is never put on the wire.
const maxCrashReportBytes = 16 << 10

// maxRetryAfter caps how long a 429's Retry-After may hold the queue back.
const maxRetryAfter = 24 * time.Hour

// CrashOutcome is what one crash report delivery attempt came to.
type CrashOutcome int

const (
	// CrashAccepted is a 202: the server has the report.
	CrashAccepted CrashOutcome = iota
	// CrashRejected is a 400 or 413: the server will never take this body,
	// so it is dropped rather than retried.
	CrashRejected
	// CrashRateLimited is a 429: try again later, after RetryAfter when the
	// server gave one.
	CrashRateLimited
	// CrashUnavailable is a transport failure, a redirect, a 5xx or another
	// 4xx (a server without the route yet answers 404): the report is
	// retried.
	CrashUnavailable
)

func (o CrashOutcome) String() string {
	switch o {
	case CrashAccepted:
		return "accepted"
	case CrashRejected:
		return "rejected"
	case CrashRateLimited:
		return "rate_limited"
	}
	return "unavailable"
}

// CrashResult is the outcome of one SendCrashReport call.
type CrashResult struct {
	Outcome    CrashOutcome
	StatusCode int
	// RetryAfter is the server's Retry-After on a 429, zero when absent.
	RetryAfter time.Duration
}

// ErrCrashReportTooLarge is returned before sending a body over 16 KiB.
var ErrCrashReportTooLarge = errors.New("cloud: crash report is larger than 16 KiB")

// SendCrashReport posts one already-encoded v1 crash payload.
//
// The request carries only Content-Type: no installation identity, no
// client-version header, no authorization and no cookies (the client has no
// cookie jar). Redirects are never followed. The body is sent as given, so
// what was validated is exactly what is sent.
func (c *Client) SendCrashReport(ctx context.Context, body []byte) (CrashResult, error) {
	if len(body) == 0 || len(body) > maxCrashReportBytes {
		return CrashResult{Outcome: CrashRejected}, ErrCrashReportTooLarge
	}
	if IsProductionEndpoint(c.endpoint) && !productionAllowed() {
		return CrashResult{Outcome: CrashUnavailable}, ErrDevelopmentBuild
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+CrashReportPath, bytes.NewReader(body))
	if err != nil {
		return CrashResult{Outcome: CrashUnavailable}, fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return CrashResult{Outcome: CrashUnavailable}, fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	// The answer is a short JSON object; nothing in it is needed beyond the
	// status, so only a bounded amount is drained for connection reuse.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	result := CrashResult{StatusCode: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusOK:
		result.Outcome = CrashAccepted
		return result, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		result.Outcome = CrashRateLimited
		result.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return result, fmt.Errorf("%w: server returned 429", ErrRateLimited)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		result.Outcome = CrashUnavailable
		return result, fmt.Errorf("%w: server answered with redirect %d", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge:
		result.Outcome = CrashRejected
		return result, fmt.Errorf("%w: server returned %d", ErrRefused, resp.StatusCode)
	default:
		result.Outcome = CrashUnavailable
		return result, fmt.Errorf("%w: server returned %d", ErrUnreachable, resp.StatusCode)
	}
}

// parseRetryAfter reads a Retry-After in seconds or as an HTTP date, capped
// at maxRetryAfter. Anything unreadable is zero.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	var d time.Duration
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		d = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(value); err == nil {
		d = at.Sub(now)
	}
	if d < 0 {
		return 0
	}
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}
