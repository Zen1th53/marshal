package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// ProblemReportPath is where a problem report the person wrote and
// submitted is posted. Automatic crash reports keep CrashReportPath and their
// structured-only payload.
const ProblemReportPath = "/v1/problem-reports"

// MaxProblemReportBytes is the largest problem report body put on the wire.
const MaxProblemReportBytes = 96 << 10

// ProblemOutcome is what one problem report delivery attempt came to.
type ProblemOutcome int

const (
	// ProblemSent is a 202: the server has the report.
	ProblemSent ProblemOutcome = iota
	// ProblemRefused is a 400, 413, 429 or another 4xx the server answered
	// with: the person is told the reason; nothing is queued.
	ProblemRefused
	// ProblemUnavailable is a transport failure, a redirect, a 404 or a 5xx:
	// the report is saved and queued.
	ProblemUnavailable
)

// ProblemResult is the outcome of one SendProblemReport call.
type ProblemResult struct {
	Outcome    ProblemOutcome
	StatusCode int
	// Reason is the server's short reason on a refusal, plain text.
	Reason string
	// RetryAfter is the server's Retry-After on a 429, zero when absent.
	RetryAfter time.Duration
}

// ErrProblemReportTooLarge is returned before sending a body over 96 KiB.
var ErrProblemReportTooLarge = errors.New("cloud: problem report is larger than 96 KiB")

// SendProblemReport posts one already-encoded problem report.
//
// Like SendCrashReport, the request carries only Content-Type: no
// installation identity, no authorization and no cookies. Redirects are never
// followed. The body is sent as given, so what was previewed is what is sent.
func (c *Client) SendProblemReport(ctx context.Context, body []byte) (ProblemResult, error) {
	if len(body) == 0 || len(body) > MaxProblemReportBytes {
		return ProblemResult{Outcome: ProblemRefused, Reason: "the report is larger than 96 KiB"}, ErrProblemReportTooLarge
	}
	if IsProductionEndpoint(c.endpoint) && !productionAllowed() {
		return ProblemResult{Outcome: ProblemUnavailable}, ErrDevelopmentBuild
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+ProblemReportPath, bytes.NewReader(body))
	if err != nil {
		return ProblemResult{Outcome: ProblemUnavailable}, fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return ProblemResult{Outcome: ProblemUnavailable}, fmt.Errorf("%w: %s", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	result := ProblemResult{StatusCode: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusAccepted:
		result.Outcome = ProblemSent
		return result, nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		result.Outcome = ProblemUnavailable
		return result, fmt.Errorf("%w: server answered with redirect %d", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500 || resp.StatusCode < 300:
		// A server without the route answers 404; a 200 is not the
		// contract's answer, so the report is kept and offered again.
		result.Outcome = ProblemUnavailable
		return result, fmt.Errorf("%w: server returned %d", ErrUnreachable, resp.StatusCode)
	}
	result.Outcome = ProblemRefused
	result.Reason = refusalReason(resp.StatusCode, answer)
	if resp.StatusCode == http.StatusTooManyRequests {
		result.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	return result, fmt.Errorf("%w: server returned %d", ErrRefused, resp.StatusCode)
}

// refusalReason is the server's message when it sent one ({"message"} or
// {"error"}, or short plain text), else the status text. It is cut to one
// line of printable characters.
func refusalReason(status int, answer []byte) string {
	var reason struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	text := ""
	if json.Unmarshal(answer, &reason) == nil {
		text = firstNonEmpty(reason.Message, reason.Error, reason.Code)
	} else if !bytes.HasPrefix(bytes.TrimSpace(answer), []byte("<")) {
		text = string(answer)
	}
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(text))
	if len([]rune(text)) > 160 {
		text = string([]rune(text)[:160]) + "…"
	}
	label := fmt.Sprintf("%d %s", status, http.StatusText(status))
	if text == "" {
		return label
	}
	return label + ": " + text
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
