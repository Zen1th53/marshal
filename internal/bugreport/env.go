package bugreport

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// BuildInfo is the build identity the CLI hands over at start (the CLI owns
// the -ldflags variables; this package must not import it).
type BuildInfo struct {
	Version   string
	Commit    string
	BuildDate string
}

var (
	buildMu sync.RWMutex
	build   = BuildInfo{Version: "dev"}
)

// SetBuild records the running binary's identity.
func SetBuild(info BuildInfo) {
	buildMu.Lock()
	defer buildMu.Unlock()
	build = info
}

func currentBuild() BuildInfo {
	buildMu.RLock()
	defer buildMu.RUnlock()
	return build
}

// Environment is the machine and build snapshot shared by the local report
// and the automatic payload. Every field is already normalised to the
// contract when it leaves CurrentEnvironment.
type Environment struct {
	Version       string     `json:"version"`
	Commit        string     `json:"commit"`
	BuildDate     string     `json:"build_date"`
	Edition       string     `json:"edition"`
	SchemaVersion string     `json:"schema_version"`
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	WSL           bool       `json:"wsl"`
	GoVersion     string     `json:"go_version"`
	TmuxVersion   string     `json:"tmux_version"`
	TermProgram   string     `json:"term_program"`
	Providers     []Provider `json:"providers"`
}

// ProviderSource returns what is already known about the provider CLIs. It
// must never run a provider binary: those can phone home or update
// themselves. The default only looks the binaries up on PATH; the version and
// login state are unknown unless a long-lived process registers a source
// that has them cached.
type ProviderSource func() []Provider

var (
	providerMu     sync.RWMutex
	providerSource ProviderSource = lookPathProviders
)

// SetProviderSource replaces the provider source; nil restores the default.
func SetProviderSource(source ProviderSource) {
	providerMu.Lock()
	defer providerMu.Unlock()
	if source == nil {
		source = lookPathProviders
	}
	providerSource = source
}

func currentProviders() []Provider {
	providerMu.RLock()
	source := providerSource
	providerMu.RUnlock()
	return normaliseProviders(source())
}

var providerBinaries = map[string]string{"claude": "claude", "codex": "codex", "agy": "agy", "opencode": "opencode"}

func lookPathProviders() []Provider {
	var out []Provider
	for _, name := range ProviderNames {
		if _, err := exec.LookPath(providerBinaries[name]); err == nil {
			out = append(out, Provider{Name: name, Version: "", Login: "unknown"})
		}
	}
	return out
}

func normaliseProviders(in []Provider) []Provider {
	out := []Provider{}
	seen := map[string]bool{}
	for _, p := range in {
		if !oneOf(p.Name, ProviderNames...) || seen[p.Name] || len(out) == maxProviders {
			continue
		}
		seen[p.Name] = true
		if !oneOf(p.Login, LoginStates...) {
			p.Login = "unknown"
		}
		p.Version = token(p.Version, 32)
		out = append(out, p)
	}
	return out
}

// CurrentEnvironment snapshots this process. It reads only cached or static
// values: it never runs tmux or a provider.
func CurrentEnvironment() Environment {
	info := currentBuild()
	return Environment{
		Version:       token(info.Version, 32),
		Commit:        normaliseCommit(info.Commit),
		BuildDate:     normaliseDate(info.BuildDate),
		Edition:       editionName,
		SchemaVersion: strconv.Itoa(store.LatestSchemaVersion),
		OS:            normaliseOS(runtime.GOOS),
		Arch:          normaliseArch(runtime.GOARCH),
		WSL:           isWSL(),
		GoVersion:     normaliseGoVersion(runtime.Version()),
		TmuxVersion:   token(tmux.CachedVersion(), 16),
		TermProgram:   termProgram(os.Getenv("TERM_PROGRAM")),
		Providers:     currentProviders(),
	}
}

var nonToken = regexp.MustCompile(`[^A-Za-z0-9._+-]`)

// token keeps only [A-Za-z0-9._+-] and caps the length.
func token(value string, limit int) string {
	value = nonToken.ReplaceAllString(strings.TrimSpace(value), "")
	if len(value) > limit {
		value = value[:limit]
	}
	return value
}

func normaliseCommit(commit string) string {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if commitPattern.MatchString(commit) {
		return commit
	}
	return ""
}

func normaliseDate(date string) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(date))
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func normaliseOS(goos string) string {
	if oneOf(goos, "darwin", "linux", "windows") {
		return goos
	}
	return "other"
}

func normaliseArch(goarch string) string {
	if oneOf(goarch, "amd64", "arm64") {
		return goarch
	}
	return "other"
}

// normaliseGoVersion keeps "go1.26.11"; a development toolchain
// ("devel go1.27-abc… +0000") becomes "devel".
func normaliseGoVersion(version string) string {
	fields := strings.Fields(version)
	if len(fields) == 0 {
		return ""
	}
	if fields[0] == "devel" {
		return "devel"
	}
	return token(fields[0], 16)
}

func termProgram(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "none"
	}
	for _, allowed := range TermPrograms {
		if strings.EqualFold(value, allowed) {
			return allowed
		}
	}
	return "other"
}

var wslProbe = func() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return true
	}
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(data)), "microsoft")
}

func isWSL() bool { return wslProbe() }
