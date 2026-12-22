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

	"github.com/Zen1th53/marshal/internal/isolatedhome"
)

// Credential holds the account secret. Governed builds also require proven
// broker exclusion. The secret is never placed in the worker environment.
type Credential struct {
	secret                 string
	socketExclusionPassed  bool
	socketExclusionFailure error
}

func (c *Credential) Authorizes(bearer string) bool {
	return c.MutationsEnabled() && subtle.ConstantTimeCompare([]byte(bearer), []byte("Bearer "+c.secret)) == 1
}

// MutationsEnabled reports whether the edition permits bearer authentication.
func (c *Credential) MutationsEnabled() bool {
	return c != nil && c.secret != "" && (!OSConfinement || c.ExclusionProven())
}

// ExclusionProven requires both the enforced launch boundary and its runtime proof.
// A credential or a successful process launch alone grants no authority.
func (c *Credential) ExclusionProven() bool {
	return c != nil && c.socketExclusionPassed && c.socketExclusionFailure == nil
}

// ExclusionReason reports the failed runtime proof without granting authority.
// Proof failure keeps observation available without mutation authority.
func (c *Credential) ExclusionReason() string {
	if !OSConfinement {
		return "operator credential required"
	}
	if c.ExclusionProven() {
		return ""
	}
	if c != nil && c.socketExclusionFailure != nil {
		return fmt.Sprintf("%s: %v", ExclusionUnavailable, c.socketExclusionFailure)
	}
	return ExclusionUnavailable
}

const ExclusionUnavailable = "operator mutations disabled: worker socket allowlist exclusion has not been proven"

// EnsureOperator creates or validates the account's private credential and
// checks worker exclusion in governed builds.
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
	// Create the stable endpoint directory before launching any workers so
	// the same fallback-directory confinement covers its records.
	if err := ensureOperatorEndpointDir(); err != nil {
		return nil, err
	}
	if !OSConfinement {
		return &Credential{secret: secret}, nil
	}
	probe := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 0")
	if output, err := CombinedOutput(probe); err != nil {
		return nil, fmt.Errorf("operator credential confinement probe: %w: %s", err, output)
	}
	// Socket proof failure preserves observation without mutation authority.
	socketError := probeSocketExclusion(ctx)
	return &Credential{secret: secret, socketExclusionPassed: socketError == nil, socketExclusionFailure: socketError}, nil
}

// ReadOperator is used only by operator clients, never by provider launches.
func ReadOperator() (string, error) {
	path, err := CredentialPath()
	if err != nil {
		return "", err
	}
	return ReadOperatorAt(path)
}

// ReadOperatorAt loads the credential paired with a private operator endpoint.
func ReadOperatorAt(path string) (string, error) {
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	if err := validateDirectory(dir); err != nil {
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

// maxOperatorSocketPath stays conservatively below the AF_UNIX sun_path limit
// (104 bytes on macOS, 108 bytes on Linux, including the trailing NUL).
const maxOperatorSocketPath = 100

const (
	operatorSocketPlaceholder         = "operator-000000000000000000000000.sock"
	fallbackOperatorSocketPlaceholder = "op-0000000000000000.sock"
)

func operatorSocketNeedsFallback(credDir string) bool {
	return len(filepath.Join(credDir, operatorSocketPlaceholder)) > maxOperatorSocketPath
}

func operatorSocketFallbackCandidates() []string {
	if isolatedhome.On() {
		return []string{stableOperatorDir()}
	}
	var candidates []string
	if x := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(x) {
		candidates = append(candidates, filepath.Join(x, "marshal-operator"))
	}
	if tmp := os.TempDir(); filepath.IsAbs(tmp) {
		candidates = append(candidates, filepath.Join(tmp, operatorDirName()))
	}
	candidates = append(candidates, stableOperatorDir())
	seen := map[string]bool{}
	result := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		dir = filepath.Clean(dir)
		if !seen[dir] {
			seen[dir] = true
			result = append(result, dir)
		}
	}
	return result
}

func canonicalPath(path string) string {
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		return canonical
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(parent, filepath.Base(path))
	}
	return filepath.Clean(path)
}

// operatorSocketFallbackDirectories lists what workers are kept away from. In
// an isolated run that includes the folder of the user's own Marshal.
func operatorSocketFallbackDirectories() []string {
	seen := map[string]bool{}
	var result []string
	for _, dir := range append(operatorSocketFallbackCandidates(), filepath.Join("/tmp", operatorDirName())) {
		canonical := canonicalPath(dir)
		if filepath.IsAbs(canonical) && !seen[canonical] {
			seen[canonical] = true
			result = append(result, canonical)
		}
	}
	return result
}

func ensureOperatorSocketFallbackDir() (string, error) {
	if _, err := isolatedhome.Prepare("/tmp"); err != nil {
		return "", err
	}
	for _, dir := range operatorSocketFallbackCandidates() {
		if len(filepath.Join(dir, fallbackOperatorSocketPlaceholder)) > maxOperatorSocketPath {
			continue
		}
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", fmt.Errorf("operator socket directory: %w", err)
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if err := validateDirectory(info); err != nil {
			return "", err
		}
		return dir, nil
	}
	return "", fmt.Errorf("no short operator socket directory available within %d bytes", maxOperatorSocketPath)
}

// OperatorSocket keeps the authority-bearing transport inside the same denied
// directory as the credential, or a short private per-user fallback directory
// (with the same worker confinement) when $HOME makes the path exceed the
// AF_UNIX sun_path limit. A worker must not impersonate a server to collect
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
	primary := filepath.Join(dir, fmt.Sprintf("operator-%x.sock", digest[:12]))
	if len(primary) <= maxOperatorSocketPath {
		return primary, nil
	}
	fallbackDir, err := ensureOperatorSocketFallbackDir()
	if err != nil {
		return "", err
	}
	canonicalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		canonicalDir = dir
	}
	fallbackDigest := sha256.Sum256([]byte(canonicalDir + "\x00" + canonical))
	return filepath.Join(fallbackDir, fmt.Sprintf("op-%x.sock", fallbackDigest[:8])), nil
}
