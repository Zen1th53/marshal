package fresh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var link = regexp.MustCompile(`^/\?t=[\w-]+$`)

// Ask returns a link that opens the page of the Marshal at this port once. key is
// what that Marshal knows the asker by.
func Ask(ctx context.Context, port int, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	page := "http://127.0.0.1:" + strconv.Itoa(port)
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, page+"/api/again", nil)
	if err != nil {
		return "", err
	}
	q.Header.Set("Origin", page)
	q.Header.Set("Authorization", "Bearer "+key)
	// Neither a proxy nor another address gets the key.
	straight := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	r, err := straight.Do(q)
	if err != nil {
		return "", errors.New("the Web page of the Marshal that runs already does not answer")
	}
	defer r.Body.Close()
	var in struct {
		Link string `json:"link"`
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in) != nil || !link.MatchString(in.Link) {
		return "", errors.New("the Marshal that runs already gave no link to its Web page")
	}
	return page + in.Link, nil
}
