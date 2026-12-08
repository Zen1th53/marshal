package usage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const maxQuotaResponse = 1 << 20

var quotaHTTP = func() *http.Client {
	// HTTP/2 frame debugging can dump Authorization. Keep authenticated
	// probes on a dedicated HTTP/1.1 transport.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			Protocols:       protocols,
			IdleConnTimeout: 90 * time.Second,
		},
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}()

// quotaGET only talks to the provider endpoint supplied by the reader. Error
// messages omit headers, response bodies and transport diagnostics.
func quotaGET(ctx context.Context, endpoint, token string, headers http.Header) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, errors.New("could not create usage request")
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := quotaHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil || os.IsTimeout(err) {
			return nil, 0, errors.New("usage request timed out")
		}
		return nil, 0, errors.New("could not reach usage endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("usage endpoint returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxQuotaResponse+1))
	if err != nil || len(data) > maxQuotaResponse {
		return nil, resp.StatusCode, errors.New("could not read usage response")
	}
	return data, resp.StatusCode, nil
}

func readQuotaFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("usage file is not a regular file within the size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err == nil && int64(len(data)) > maxBytes {
		err = errors.New("usage file exceeds the size limit")
	}
	return data, err
}

func appendUsageWindow(q *Quota, now time.Time, label string, used *float64, reset time.Time) {
	switch {
	case used == nil || reset.IsZero():
		q.Err = "Usage window is missing a percentage or reset time."
	case *used < 0 || *used > 100:
		q.Err = "Usage percentage is out of range."
	case !reset.After(now):
		if q.Reason == "" {
			q.Reason = ReasonReset
		}
	default:
		q.Windows = append(q.Windows, Window{Label: label, LeftPercent: 100 - *used, ResetsAt: reset})
	}
}

func finishLiveQuota(q Quota) Quota {
	if len(q.Windows) > 0 {
		q.Known, q.AsOf, q.Reason = true, q.ReadAt, ""
	} else if q.Err != "" {
		q.Reason = ReasonMalformed
	} else if q.Reason == "" {
		q.Reason = ReasonNotReported
	}
	return q
}
