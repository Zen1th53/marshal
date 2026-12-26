package send

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// switchName is the environment variable that turns all sending off, or names
// another server.
const switchName = "MARSHAL_CLOUD_ENDPOINT"

// Address returns where reports go, or "" when nothing may be sent. The user's
// environment variable goes before the address that Marshal was given.
func Address(given string) string {
	set := strings.TrimSpace(os.Getenv(switchName))
	switch strings.ToLower(set) {
	case "off", "none", "disabled", "0", "false":
		return ""
	case "":
		set = given
	}
	return strings.TrimRight(set, "/")
}

// Post sends one report. Nothing but the report itself is sent with it.
func Post(ctx context.Context, address, path string, body []byte) error {
	u, err := url.Parse(address)
	if err != nil {
		return err
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return errors.New("the address is not https")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusAccepted { // the only answer of a server that has it
		return errors.New(response.Status)
	}
	return nil
}

// Write puts a report into a file of its own and returns its path.
func Write(folder string, body []byte) (string, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	readable, err := Readable(body)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp(folder, "report-"+time.Now().Format("20060102-150405")+"-*.json")
	if err != nil {
		return "", err
	}
	_, err = file.Write(readable)
	if err == nil {
		err = file.Sync()
	}
	if closing := file.Close(); err == nil {
		err = closing
	}
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return filepath.Clean(file.Name()), nil
}

// Readable returns a report as it stands in a file: one field on each line.
func Readable(body []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, body, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
