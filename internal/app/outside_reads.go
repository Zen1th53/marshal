package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/claude"
	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/permission"
)

type outsideReadHintKey struct{}

// withOutsideReadHints carries the governed task's own text (description,
// expected outputs) to the sandbox builder, which may mount absolute folders
// it names read-only. Only the private edition reads the hints.
func withOutsideReadHints(ctx context.Context, texts ...string) context.Context {
	joined := strings.Join(texts, "\n")
	if strings.TrimSpace(joined) == "" {
		return ctx
	}
	return context.WithValue(ctx, outsideReadHintKey{}, joined)
}

// withProcess05OutsideReadHints hints everything the approved task states:
// its description, the goal outcome and constraints it carries, its expected
// outputs, verification obligations and required evidence. A Marshal often
// names the outside path only in the evidence it requires.
func withProcess05OutsideReadHints(ctx context.Context, task execution.TaskExecution, pkg execution.ConstraintPackage) context.Context {
	texts := []string{task.Description, pkg.TaskDescription, pkg.GoalOutcome}
	for _, group := range [][]string{pkg.HardConstraints, pkg.ExpectedOutputs, pkg.VerificationObligations, task.RequiredEvidence} {
		texts = append(texts, group...)
	}
	return withOutsideReadHints(ctx, texts...)
}

func outsideReadHints(ctx context.Context) string {
	text, _ := ctx.Value(outsideReadHintKey{}).(string)
	return text
}

var outsidePathPattern = regexp.MustCompile("(?:^|[\\s\"'`(=:,])((?:~/|/)[^\\s\"'`()<>,;]+)")

// outsidePathCandidates returns the absolute paths a text names, with "~/"
// expanded against home and trailing sentence punctuation removed.
func outsidePathCandidates(text, home string) []string {
	var paths []string
	seen := map[string]bool{}
	for _, match := range outsidePathPattern.FindAllStringSubmatch(text, -1) {
		path := strings.TrimRight(match[1], ".:!?")
		if strings.HasPrefix(path, "~/") {
			if home == "" {
				continue
			}
			path = filepath.Join(home, path[2:])
		}
		path = filepath.Clean(path)
		if path == "/" || seen[path] {
			continue
		}
		seen[path] = true
		paths = append(paths, path)
	}
	return paths
}

// credentialRootNames are the per-user credential and provider state stores
// a worker never sees through an outside read, matching the roots the CLI
// installation mount protects plus the common key, token and browser stores.
var credentialRootNames = []string{
	".codex", ".claude", ".claude.json", ".gemini", ".opencode", ".antigravity", ".config",
	".docker", ".password-store", ".pki", ".mozilla", ".vault-token", ".local/share/keyrings",
	".local/share/opencode", ".marshal", ".marshal-extreme",
}

const (
	netrcName          = ".netrc"
	gitCredentialsName = ".git-credentials"
)

// These paths require an owner decision even when an older read grant covers
// them. Provider history is still readable through the normal grant path.
var ownerReadLocations = []string{
	".ssh", ".aws", ".gnupg", ".config/gcloud", ".azure", ".kube",
	".docker/config.json", netrcName, gitCredentialsName, "Library/Keychains",
}

var providerAuthNames = []string{
	"auth.json", "credentials.json", ".credentials.json", "oauth_creds.json",
}

func ownerReadPaths(home string) []string {
	var paths, providerHomes []string
	if home != "" {
		for _, name := range ownerReadLocations {
			paths = append(paths, filepath.Join(home, name))
		}
		for _, name := range []string{".codex", ".claude", ".gemini", ".config/codex", ".config/claude", ".config/gemini"} {
			providerHomes = append(providerHomes, filepath.Join(home, name))
		}
		profiles, _ := filepath.Glob(filepath.Join(home, ".codex-*"))
		providerHomes = append(providerHomes, profiles...)
	}
	providerHomes = append(providerHomes, codex.GovernedCodexHomeDir(), claude.GovernedClaudeHomeDir())
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "GEMINI_CLI_HOME", "GEMINI_HOME"} {
		if dir := os.Getenv(key); dir != "" {
			providerHomes = append(providerHomes, dir)
		}
	}
	if codexStartEnv != "" {
		providerHomes = append(providerHomes, codexStartEnv)
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		for _, name := range []string{"codex", "claude", "gemini"} {
			providerHomes = append(providerHomes, filepath.Join(xdg, name))
		}
	}
	for _, dir := range providerHomes {
		for _, name := range providerAuthNames {
			if path, err := filepath.Abs(filepath.Join(dir, name)); err == nil {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// CredentialReadPath examines both the requested name and the resolved target
// so neither an alias to a protected place nor a link out of it is automatic.
func CredentialReadPath(path string) bool {
	resolved, _ := filepath.EvalSymlinks(path)
	return credentialReadPath(path, resolved)
}

// PrepareReadPermission pins the protected target and the decision deadline
// before the request is published or stored for recovery.
func PrepareReadPermission(req permission.Request) permission.Request {
	if req.Kind != "read" || req.ReadOncePath != "" {
		return req
	}
	resolved, _ := filepath.EvalSymlinks(req.Object)
	if !credentialReadPath(req.Object, resolved) {
		return req
	}
	if resolved == "" {
		resolved = filepath.Clean(req.Object)
	}
	req.ReadOncePath = resolved
	req.ReadOnceUntil = time.Now().Add(2 * time.Minute).UnixNano()
	req.OwnerConfirmation = true
	req.Scope = "one read, read-only"
	return req
}

func credentialReadPath(path, resolved string) bool {
	home, _ := os.UserHomeDir()
	if path != "" && !filepath.IsAbs(path) {
		path, _ = filepath.Abs(path)
	}
	if resolved != "" && !filepath.IsAbs(resolved) {
		resolved, _ = filepath.Abs(resolved)
	}
	return inReadLocations(path, resolved, ownerReadPaths(home))
}

func inReadLocations(path, resolved string, locations []string) bool {
	for _, location := range locations {
		if readPathWithin(location, path) || readPathWithin(location, resolved) {
			return true
		}
		if target, err := filepath.EvalSymlinks(location); err == nil &&
			(readPathWithin(target, path) || readPathWithin(target, resolved)) {
			return true
		}
	}
	return false
}

func readPathWithin(root, path string) bool {
	if path == "" {
		return false
	}
	if runtime.GOOS == "darwin" {
		root, path = strings.ToLower(root), strings.ToLower(path)
	}
	return sameOrWithin(root, path)
}

// credentialFileNames are hidden wherever they appear directly inside an
// outside folder.
var credentialFileNames = map[string]bool{
	"id_rsa": true, "id_ed25519": true, "id_ecdsa": true, ".vault-token": true, ".env": true,
	"credentials": true, "service-account.json": true,
}

func credentialFileName(name string) bool {
	name = strings.ToLower(name)
	if credentialFileNames[name] {
		return true
	}
	for _, authName := range providerAuthNames {
		if name == authName {
			return true
		}
	}
	return name == netrcName || name == gitCredentialsName
}

func within(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func sameOrWithin(root, candidate string) bool {
	return filepath.Clean(root) == filepath.Clean(candidate) || within(root, candidate)
}

// outsideReadExcluded reports folders an outside read never mounts: the
// filesystem and system roots, HOME itself or its ancestors, anything that
// holds or sits in the project, and credential stores.
func outsideReadExcluded(folder, home, project string) bool {
	for _, system := range []string{"/usr", "/bin", "/lib", "/lib64", "/etc", "/proc", "/sys", "/dev", "/run", "/boot", "/var/run"} {
		if sameOrWithin(system, folder) {
			return true
		}
		if resolved, err := filepath.EvalSymlinks(system); err == nil && (sameOrWithin(resolved, folder) || within(folder, resolved)) {
			return true
		}
	}
	for _, broad := range []string{"/tmp", "/home"} {
		resolved, _ := filepath.EvalSymlinks(broad)
		if folder == broad || folder == resolved {
			return true
		}
	}
	if folder == "/" || (home != "" && sameOrWithin(folder, home)) {
		return true
	}
	if inReadLocations(folder, folder, ownerReadPaths(home)) {
		return true
	}
	if project != "" && (sameOrWithin(folder, project) || sameOrWithin(project, folder)) {
		return true
	}
	// MARSHAL's own temporary state (honeypot homes with synthetic
	// credentials, probe worktrees, schema files) is named in evidence a
	// verifier reads; it is never an owner's outside folder.
	if tmp, err := filepath.EvalSymlinks(os.TempDir()); err == nil && within(tmp, folder) {
		rel, _ := filepath.Rel(tmp, folder)
		if strings.HasPrefix(strings.SplitN(rel, string(filepath.Separator), 2)[0], "marshal") {
			return true
		}
	}
	if home != "" {
		for _, name := range credentialRootNames {
			path := filepath.Join(home, name)
			if sameOrWithin(path, folder) {
				return true
			}
			if resolved, err := filepath.EvalSymlinks(path); err == nil && sameOrWithin(resolved, folder) {
				return true
			}
		}
	}
	return false
}

// outsideReadMasks lists what to hide inside one mounted folder: credential
// roots below it, MARSHAL state directories, credential-named files and Unix
// sockets among its direct children, and every explicitly denied folder.
func outsideReadMasks(folder, home string, denied []string) (dirs, files []string, err error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	add := func(path string, info os.FileInfo) {
		if info.IsDir() {
			dirs = append(dirs, path)
		} else {
			files = append(files, path)
		}
	}
	seen := map[string]bool{}
	consider := func(path string) {
		rel, err := filepath.Rel(folder, path)
		if err != nil || rel == "." || !filepath.IsLocal(rel) || seen[path] {
			return
		}
		info, err := root.Lstat(rel)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			// A link is resolved inside the sandbox, where its target is
			// either masked at its own path or not mounted at all.
			return
		}
		seen[path] = true
		add(path, info)
	}
	if home != "" {
		for _, name := range credentialRootNames {
			path := filepath.Join(home, name)
			consider(path)
			if resolved, err := filepath.EvalSymlinks(path); err == nil {
				consider(resolved)
			}
		}
	}
	for _, path := range denied {
		consider(path)
	}
	for _, path := range ownerReadPaths(home) {
		consider(path)
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			consider(resolved)
		}
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(folder, name)
		switch {
		case entry.Type()&os.ModeSocket != 0, credentialFileName(name),
			name == ".marshal" || name == ".marshal-extreme":
			consider(path)
		}
	}
	return dirs, files, nil
}
