package opencodecli

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/memory/security"
)

// IsErrorEvent identifies a provider or session failure even when the CLI exits zero.
func IsErrorEvent(event map[string]any) bool {
	return event["type"] == "error"
}

// StreamError carries the safe diagnostic and cooldown metadata from OpenCode.
type StreamError struct {
	Message    string
	RateLimit  bool
	RetryAfter time.Duration
}

func (e *StreamError) Error() string {
	if e.Message == "" {
		return "OpenCode reported a stream error"
	}
	return "OpenCode reported a stream error: " + e.Message
}

// ParseErrorEvent reads the 2.x structured error or the 1.x error.data payload.
func ParseErrorEvent(event map[string]any) *StreamError {
	if !IsErrorEvent(event) {
		return nil
	}
	data, _ := event["error"].(map[string]any)
	kind, _ := data["type"].(string)
	if legacy, ok := data["data"].(map[string]any); ok {
		data = legacy
	}
	message, _ := data["message"].(string)
	// Some upstream errors echo the response body in the diagnostic itself.
	response, _ := data["response"].(map[string]any)
	body, _ := response["body"].(string)
	legacyBody, _ := data["responseBody"].(string)
	for _, raw := range []string{body, legacyBody} {
		if raw = strings.TrimSpace(raw); raw != "" {
			message = strings.ReplaceAll(message, raw, "[response omitted]")
		}
	}
	status, _ := data["status"].(float64)
	if status == 0 {
		status, _ = data["statusCode"].(float64)
	}
	rateLimit := status == 429
	switch kind {
	case "provider.rate-limit", "provider.quota", "provider.go-limit", "provider.free-limit",
		"provider.budget-limit", "provider.model-budget-limit", "provider.chatgpt-limit", "provider.chatgpt-workspace-limit":
		rateLimit = true
	}
	message, _ = (&security.Firewall{}).Redact(message)
	if kind == "provider.auth" || status == 401 {
		if message == "" {
			message = "authentication required"
		} else {
			message = "authentication required: " + message
		}
		rateLimit = false
	}
	result := &StreamError{Message: adapter.DiagnosticSummary(message, 800), RateLimit: rateLimit}
	if value, present := data["retryAfterMs"]; present {
		ms, _ := value.(float64)
		result.RetryAfter = retryDuration(ms, time.Millisecond)
	} else if headers, ok := data["responseHeaders"].(map[string]any); ok {
		result.RetryAfter = retryAfterHeaders(headers)
	}
	return result
}

func retryDuration(value float64, unit time.Duration) time.Duration {
	ns := value * float64(unit)
	if ns > 0 && ns < float64(math.MaxInt64) {
		return time.Duration(ns)
	}
	return 0
}

func retryAfterHeaders(headers map[string]any) time.Duration {
	var seconds, milliseconds string
	for name, value := range headers {
		switch strings.ToLower(name) {
		case "retry-after-ms":
			milliseconds, _ = value.(string)
		case "retry-after":
			seconds, _ = value.(string)
		}
	}
	if ms, err := strconv.ParseFloat(strings.TrimSpace(milliseconds), 64); err == nil {
		if delay := retryDuration(ms, time.Millisecond); delay > 0 {
			return delay
		}
	}
	seconds = strings.TrimSpace(seconds)
	if s, err := strconv.ParseFloat(seconds, 64); err == nil {
		return retryDuration(s, time.Second)
	}
	if reset, err := http.ParseTime(seconds); err == nil {
		return max(time.Until(reset), 0)
	}
	return 0
}
