package app

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/policy"
)

//go:embed defaults/*.yaml
var projectDefaults embed.FS

var defaultProjectFiles = []string{
	"CAPABILITIES.yaml",
	"PACK-VERSION.yaml",
	"RUNTIME-VERSION.yaml",
}

// embeddedCoreFile returns Marshal's own copy of a core project file, checked
// against the release digest. The copy in the project is a mirror for people
// to read; Marshal never takes a value from it.
func embeddedCoreFile(name string) ([]byte, error) {
	data, err := fs.ReadFile(projectDefaults, pathpkg.Join("defaults", name))
	if err != nil {
		return nil, fmt.Errorf("read embedded project default %s: %w", name, err)
	}
	if err := constitution.VerifyCoreFile(name, data); err != nil {
		return nil, err
	}
	return data, nil
}

// verifyEmbeddedCore checks the core files and protocols inside this binary
// against the release digests.
func verifyEmbeddedCore() error {
	for _, name := range defaultProjectFiles {
		if _, err := embeddedCoreFile(name); err != nil {
			return err
		}
	}
	return constitution.VerifyCoreProtocols()
}

// embeddedPolicy is the permission policy Marshal enforces: always its own,
// whatever the project's CAPABILITIES.yaml says. The policy package reads from
// a path only, so the bytes pass through a private file that is removed again.
// A confined process may have no usable temporary folder; the project's state
// folder, which opening needs anyway, then holds the file.
func embeddedPolicy(stateDir string) (_ *policy.Engine, retErr error) {
	data, err := embeddedCoreFile(constitution.CoreCapabilities)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "marshal-policy-")
	if err != nil {
		dir, err = os.MkdirTemp(stateDir, "marshal-policy-")
	}
	if err != nil {
		return nil, fmt.Errorf("prepare capability policy: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil && retErr == nil {
			retErr = fmt.Errorf("remove temporary capability policy: %w", err)
		}
	}()
	path := filepath.Join(dir, constitution.CoreCapabilities)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, fmt.Errorf("prepare capability policy: %w", err)
	}
	return policy.Load(path)
}

// ChangedCoreCopies names the core files whose copy in the project differs
// from Marshal's own. It only reads. A missing or unreadable copy is not
// listed: opening the project and marshal doctor report those themselves.
func ChangedCoreCopies(root string) []string {
	var changed []string
	for _, name := range defaultProjectFiles {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err == nil && constitution.VerifyCoreFile(name, data) != nil {
			changed = append(changed, name)
		}
	}
	return changed
}

// CoreCopyNotice is the one line that tells the owner about a changed copy.
func CoreCopyNotice(name string) string {
	return name + " was changed outside Marshal; Marshal uses its own copy"
}

func ensureProjectDefaults(root string) error {
	for _, name := range defaultProjectFiles {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		switch {
		case err == nil:
			if !info.Mode().IsRegular() {
				return fmt.Errorf("project default %s is not a regular file", path)
			}
			continue
		case !os.IsNotExist(err):
			return fmt.Errorf("inspect project default %s: %w", path, err)
		}

		data, err := embeddedCoreFile(name)
		if err != nil {
			return err
		}
		if err := createProjectDefault(path, data); err != nil {
			return err
		}
	}
	return nil
}

func createProjectDefault(path string, data []byte) (retErr error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create project default %s: %w", path, err)
	}
	remove := true
	defer func() {
		if closeErr := file.Close(); retErr == nil && closeErr != nil {
			retErr = fmt.Errorf("close project default %s: %w", path, closeErr)
		}
		if remove || retErr != nil {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write project default %s: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync project default %s: %w", path, err)
	}
	remove = false
	return nil
}
