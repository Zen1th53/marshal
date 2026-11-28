package workerlaunch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Credential holds the account secret after a direct-read confinement probe.
// Authorization additionally requires proven broker exclusion. Its secret is
// never placed in the worker envelope.
type Credential struct {
	secret                 string
	socketExclusionPassed  bool
	socketExclusionFailure error
}

func (c *Credential) Authorizes(bearer string) bool {
	return c != nil && c.ExclusionProven() && subtle.ConstantTimeCompare([]byte(bearer), []byte("Bearer "+c.secret)) == 1
}

// ExclusionProven remains false until a socket allowlist is enforced and
// verified inside the actual worker boundary. File readability is insufficient.
func (c *Credential) ExclusionProven() bool { return false }

// ExclusionReason reports the failed runtime proof without granting authority.
// A passing probe still requires complete enforcement on every launch path.
func (c *Credential) ExclusionReason() string {
	if c != nil && c.socketExclusionFailure != nil {
		return fmt.Sprintf("%s: %v", ExclusionUnavailable, c.socketExclusionFailure)
	}
	return ExclusionUnavailable
}

const ExclusionUnavailable = "operator mutations disabled: worker socket allowlist exclusion has not been proven"

// EnsureOperator creates or validates the account's private credential, requires
// direct file exclusion, and records the socket exclusion probe result. These
// probes alone do not enable operator mutations without a complete allowlist.
func EnsureOperator(ctx context.Context) (*Credential, error) {
	path, err := CredentialPath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if err := validateDirectory(info); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil && !os.IsExist(err) {
			return nil, err
		}
		if err == nil {
			_, writeErr := f.WriteString(hex.EncodeToString(secret[:]))
			syncErr := f.Sync()
			closeErr := f.Close()
			if writeErr != nil {
				return nil, writeErr
			}
			if syncErr != nil {
				return nil, syncErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
		}
	} else if err != nil {
		return nil, err
	}
	secret, err := ReadOperator()
	if err != nil {
		return nil, err
	}
	probe := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 0")
	if output, err := CombinedOutput(probe); err != nil {
		return nil, fmt.Errorf("operator credential confinement probe: %w: %s", err, output)
	}
	// Socket probe failure leaves observation available but never grants mutation
	// authority. Even a passing probe is insufficient until the API/MCP-only
	// allowlist is implemented on every supported worker launch path.
	socketError := probeSocketExclusion(ctx)
	return &Credential{secret: secret, socketExclusionPassed: socketError == nil, socketExclusionFailure: socketError}, nil
}

// ReadOperator is used only by operator clients, never by provider launches.
func ReadOperator() (string, error) {
	path, err := CredentialPath()
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if err := validateCredential(info); err != nil {
		return "", err
	}
	value, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	decoded, err := hex.DecodeString(string(value))
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("invalid operator credential")
	}
	return string(value), nil
}

// OperatorSocket keeps the authority-bearing transport inside the same denied
// directory as the credential. A worker must not impersonate a server to collect
// a credential from a trusted client through a socket in its writable project.
func OperatorSocket(runtimeDir string) (string, error) {
	path, err := CredentialPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if err := validateDirectory(info); err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(runtimeDir)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(canonical))
	return filepath.Join(dir, fmt.Sprintf("operator-%x.sock", digest[:12])), nil
}
