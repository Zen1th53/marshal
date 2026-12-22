package workerlaunch

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
)

// OperatorEndpoint locates the private owner socket even when the next
// launcher uses a different HOME. The record contains paths only.
type OperatorEndpoint struct {
	Socket, Credential string
}

// stableOperatorDir is also covered by the worker socket exclusions.
// It does not follow HOME: a launch with another HOME finds the running host
// through it. Only an isolated test run has one of its own.
func stableOperatorDir() string {
	return filepath.Join(isolatedhome.Path("/tmp"), operatorDirName())
}

func operatorDirName() string {
	return fmt.Sprintf("marshal-operator-%d", os.Geteuid())
}

func ensureOperatorEndpointDir() error {
	if _, err := isolatedhome.Prepare("/tmp"); err != nil {
		return err
	}
	dir := stableOperatorDir()
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return checkOperatorEndpointDir(dir)
}

func checkOperatorEndpointDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	return validateDirectory(info)
}

func operatorEndpointPath(runtimeDir string) (string, error) {
	canonical, err := filepath.EvalSymlinks(runtimeDir)
	if err != nil {
		return "", err
	}
	dir := stableOperatorDir()
	if err := checkOperatorEndpointDir(dir); err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(canonical))
	return filepath.Join(dir, fmt.Sprintf("centre-%x.json", digest[:12])), nil
}

// PublishOperatorEndpoint is called while the runtime holds its owner lock
// and the authenticated socket is listening.
func PublishOperatorEndpoint(runtimeDir, socket string) (func(), error) {
	path, err := operatorEndpointPath(runtimeDir)
	if err != nil {
		return nil, err
	}
	credential, err := CredentialPath()
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".centre-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(OperatorEndpoint{socket, credential}), f.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	return func() { _ = os.Remove(path) }, nil
}

func FindOperatorEndpoint(runtimeDir string) (OperatorEndpoint, error) {
	var endpoint OperatorEndpoint
	path, err := operatorEndpointPath(runtimeDir)
	if err != nil {
		return endpoint, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return endpoint, err
	}
	if err := validateCredential(info); err != nil {
		return endpoint, err
	}
	f, err := os.Open(path)
	if err != nil {
		return endpoint, err
	}
	defer f.Close()
	err = json.NewDecoder(io.LimitReader(f, 16<<10)).Decode(&endpoint)
	if err != nil || !filepath.IsAbs(endpoint.Socket) || !filepath.IsAbs(endpoint.Credential) {
		return OperatorEndpoint{}, errors.New("invalid private operator endpoint record")
	}
	return endpoint, nil
}
