package find

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Newest returns the version and the page of the newest release. api and pages
// are the addresses of the repository at the GitHub API and on the website. When
// the API does not answer, for example because a shared network has used up its
// limit, the website's link to the newest release is followed instead.
func Newest(ctx context.Context, api, pages string) (version, page string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if version, page, err = fromAPI(ctx, api); err == nil {
		return version, page, nil
	}
	return fromPages(ctx, pages)
}

func fromAPI(ctx context.Context, api string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/releases/latest", nil)
	if err != nil {
		return "", "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", errors.New(response.Status)
	}
	var release struct {
		Tag  string `json:"tag_name"`
		Page string `json:"html_url"`
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return "", "", errors.New("invalid release response")
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return "", "", err
	}
	if _, ok := parse(release.Tag); !ok {
		return "", "", errors.New("no version in the answer")
	}
	return release.Tag, webPage(release.Page), nil
}

// webPage lets only a web address through, since a click opens it.
func webPage(address string) string {
	if u, err := url.Parse(address); err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return address
}

func fromPages(ctx context.Context, pages string) (string, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, pages+"/releases/latest", nil)
	if err != nil {
		return "", "", err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return "", "", err
	}
	response.Body.Close()
	if response.StatusCode < 300 || response.StatusCode >= 400 {
		return "", "", errors.New("no release redirect")
	}
	location, err := response.Location()
	if err != nil {
		return "", "", err
	}
	_, tag, _ := strings.Cut(location.Path, "/releases/tag/")
	if _, ok := parse(tag); !ok {
		return "", "", errors.New("no version in the address")
	}
	return tag, webPage(location.String()), nil
}

// IsRelease reports whether a version is one of a release, like v1.2.3.
func IsRelease(version string) bool {
	_, ok := parse(version)
	return ok
}

// Newer reports whether candidate is a later release than current. It is false
// when one of them is not the version of a release.
func Newer(current, candidate string) bool {
	a, ok := parse(current)
	b, ok2 := parse(candidate)
	if !ok || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return b[i] > a[i]
		}
	}
	return false
}

// parse reads a plain v1.2.3. Anything with a suffix is refused, because putting
// it into the wrong order would offer an older program as an update.
func parse(version string) ([3]int, bool) {
	var numbers [3]int
	if len(version) > 33 {
		return numbers, false
	}
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != 3 {
		return numbers, false
	}
	for i, part := range parts {
		if len(part) > 1 && part[0] == '0' {
			return numbers, false
		}
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil {
			return numbers, false
		}
		numbers[i] = int(n)
	}
	return numbers, true
}
