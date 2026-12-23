// Package workerlaunch applies the operator credential boundary before provider
// processes start, including providers that another program starts for Marshal.
package workerlaunch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// OperatorFolder is the folder in the owner's home with the credential.
const OperatorFolder = ".marshal-operator"

// CredentialPath is deliberately independent of project and provider settings:
// workers in another project must not inherit access to the operator credential.
func CredentialPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, OperatorFolder, "credential"), nil
}

// DeniedTmuxSocketEnv names the socket of the tmux server around the terminal
// that started a Marshal host. The host does not inherit TMUX itself, but its
// workers must still be kept away from that server.
const DeniedTmuxSocketEnv = "MARSHAL_DENIED_TMUX_SOCKET"

// darwinResolverSocket is the system DNS resolver endpoint on macOS.
const darwinResolverSocket = "/private/var/run/mDNSResponder"

// Prepare scrubs operator authority and checks explicit protocol descriptors.
// Governed builds also install an OS boundary before the provider starts.
// Call the returned cleanup after a startup failure or after waiting for exit.
func Prepare(cmd *exec.Cmd) (func(), error) {
	path, err := CredentialPath()
	if err != nil {
		return nil, err
	}
	return prepare(cmd, path)
}

// PrepareSupervised protects a trusted sandbox bootstrap whose final executable
// installs the inherited socket filter after its namespaces are established.
func PrepareSupervised(cmd *exec.Cmd) error {
	path, err := CredentialPath()
	if err != nil {
		return err
	}
	binary, err := bubblewrapBinary()
	if err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(cmd.Path)
	if err != nil {
		return fmt.Errorf("untrusted worker sandbox bootstrap: %w", err)
	}
	trusted, err := filepath.EvalSymlinks(binary)
	if err != nil || canonical != trusted {
		return fmt.Errorf("untrusted worker sandbox bootstrap")
	}
	// A caller may discover the system tool through a PATH symlink. Execute
	// through our trusted path so later replacement of that alias has no effect.
	cmd.Path = binary
	cmd.Args[0] = binary
	return prepareCommand(cmd, path, true, "", "")
}

func prepare(cmd *exec.Cmd, path string) (func(), error) {
	if !OSConfinement {
		_, err := prepareLaunch(cmd, path, false)
		return func() {}, err
	}
	bootstrap := socketSandboxCommand(append([]string{cmd.Path}, cmd.Args[1:]...))
	if bootstrap {
		binary, err := bubblewrapBinary()
		if err != nil {
			return nil, err
		}
		// Pin automatically recognized envelopes just like PrepareSupervised:
		// a mutable PATH alias must not replace the trusted bootstrap later.
		cmd.Path, cmd.Args[0] = binary, binary
	}
	argv, rules, temp, err := codexOuterSandbox(runtime.GOOS, append([]string{cmd.Path}, cmd.Args[1:]...), workerenv.ChildEnv(cmd.Environ()).Set, cmd.Dir)
	if err != nil {
		return nil, err
	}
	if rules != "" {
		cmd.Path, cmd.Args = argv[0], argv
	}
	cleanup := codexScratchCleanup(temp)
	if err := prepareCommand(cmd, path, bootstrap, rules, relayForCodexRules(rules, argv)); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

func relayForCodexRules(rules string, argv []string) string {
	if rules == "" {
		return ""
	}
	return codexMCPRelay(argv)
}

func prepareLaunch(cmd *exec.Cmd, path string, requireDirectory bool) (string, error) {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = scrub(workerenv.ChildEnv(env).Set, path)
	directory := filepath.Dir(path)
	dirInfo, err := os.Lstat(directory)
	if err != nil && (requireDirectory || !os.IsNotExist(err)) {
		return "", err
	}
	if err == nil {
		if err := validateDirectory(dirInfo); err != nil {
			return "", err
		}
		directory, err = filepath.EvalSymlinks(directory)
		if err != nil {
			return "", err
		}
	}
	canonical := filepath.Join(directory, filepath.Base(path))
	cmd.Env = scrub(cmd.Env, canonical)
	info, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("operator credential boundary: %w", err)
	}
	if err == nil {
		if err := validateCredential(info); err != nil {
			return "", err
		}
	}
	files := append([]*os.File(nil), cmd.ExtraFiles...)
	for _, stream := range []any{cmd.Stdin, cmd.Stdout, cmd.Stderr} {
		if file, ok := stream.(*os.File); ok {
			files = append(files, file)
		}
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		fdInfo, err := f.Stat()
		if err != nil {
			return "", err
		}
		// A directory descriptor can retain access to the original filesystem
		// across a mount boundary, including a credential created after launch.
		// Provider protocols use pipes. An inherited socket could already be
		// connected to a host broker, bypassing pathname and network isolation.
		if fdInfo.IsDir() {
			return "", fmt.Errorf("operator credential boundary: directory descriptor refused")
		}
		if fdInfo.Mode()&os.ModeSocket != 0 {
			return "", fmt.Errorf("operator credential boundary: socket descriptor refused")
		}
		if info != nil && os.SameFile(info, fdInfo) {
			return "", fmt.Errorf("operator credential boundary: credential descriptor refused")
		}
	}

	return canonical, nil
}

func prepareCommand(cmd *exec.Cmd, path string, bootstrap bool, additionalRules, codexRelay string) error {
	// Explicitly supervised launches also use this mount target in default
	// builds. Create it before bubblewrap can make a world-readable mount point.
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("operator credential directory: %w", err)
	}
	canonical, err := prepareLaunch(cmd, path, true)
	if err != nil {
		return err
	}
	directory := filepath.Dir(canonical)
	args := append([]string{cmd.Path}, cmd.Args[1:]...)
	// This assertion runs inside the boundary and must succeed before any worker
	// code executes. Failure never falls back to an unrestricted launch.
	args = append([]string{"/bin/sh", "-c", `if [ -r "$1" ]; then echo 'operator credential confinement failed' >&2; exit 125; fi; shift; exec "$@"`, "credential-boundary", canonical}, args...)
	socketDirectories := tmuxSocketDirectories()
	switch runtime.GOOS {
	case "darwin":
		var ancestors strings.Builder
		for ancestor := filepath.Dir(directory); ; ancestor = filepath.Dir(ancestor) {
			ancestors.WriteString(" (literal " + strconv.Quote(ancestor) + ")")
			if ancestor == filepath.Dir(ancestor) {
				break
			}
		}
		profile := `(version 1)(allow default)` + additionalRules + `(deny file-read* file-write* (subpath ` + strconv.Quote(directory) + `))(deny file-write-unlink` + ancestors.String() + `)(deny network-outbound network-inbound (subpath ` + strconv.Quote(directory) + `))(deny process-info* (target others))`
		for _, fallbackDir := range operatorSocketFallbackDirectories() {
			if fallbackDir == directory {
				continue
			}
			profile += `(deny file-read* file-write* (subpath ` + strconv.Quote(fallbackDir) + `))(deny network-outbound network-inbound (subpath ` + strconv.Quote(fallbackDir) + `))`
			for ancestor := filepath.Dir(fallbackDir); ; ancestor = filepath.Dir(ancestor) {
				profile += `(deny file-write-unlink (literal ` + strconv.Quote(ancestor) + `))`
				if ancestor == filepath.Dir(ancestor) {
					break
				}
			}
		}
		// Deny every outbound Unix connection, including brokers outside the
		// known tmux directories and sockets moved to a different pathname.
		// Only host-registered worker protocol endpoints are exceptions.
		unixDeny := `(deny network-outbound (require-all (remote unix-socket)`
		grants := allowedWorkerSockets()
		if codexRelay != "" {
			grants = append(grants, codexRelay)
		}
		for _, socket := range grants {
			unixDeny += `(require-not (literal ` + strconv.Quote(socket) + `))`
			profile += `(allow network-outbound (literal ` + strconv.Quote(socket) + `))`
			// A granted name must not be replaced or moved by a worker.
			profile += `(deny file-write* (literal ` + strconv.Quote(socket) + `))`
			for ancestor := filepath.Dir(socket); ; ancestor = filepath.Dir(ancestor) {
				profile += `(deny file-write-unlink (literal ` + strconv.Quote(ancestor) + `))`
				if ancestor == filepath.Dir(ancestor) {
					break
				}
			}
		}
		// Name resolution on macOS goes through mDNSResponder's Unix socket.
		// Without it every provider fails with ENOTFOUND, so it is the one
		// system endpoint a worker may connect to.
		unixDeny += `(require-not (literal ` + strconv.Quote(darwinResolverSocket) + `))`
		profile += `(allow network-outbound (literal ` + strconv.Quote(darwinResolverSocket) + `))`
		profile += `(deny file-write* (literal ` + strconv.Quote(darwinResolverSocket) + `))`
		for ancestor := filepath.Dir(darwinResolverSocket); ; ancestor = filepath.Dir(ancestor) {
			profile += `(deny file-write-unlink (literal ` + strconv.Quote(ancestor) + `))`
			if ancestor == filepath.Dir(ancestor) {
				break
			}
		}
		profile += unixDeny + `))`
		for _, socketDirectory := range socketDirectories {
			profile += "(deny network-outbound network-inbound (subpath " + strconv.Quote(socketDirectory) + "))"
			// Socket filters follow pathnames. Prevent a worker from moving a
			// host socket or an ancestor outside the denied pathname subtree.
			profile += "(deny file-write* (subpath " + strconv.Quote(socketDirectory) + "))"
			for ancestor := filepath.Dir(socketDirectory); ; ancestor = filepath.Dir(ancestor) {
				profile += "(deny file-write-unlink (literal " + strconv.Quote(ancestor) + "))"
				if ancestor == filepath.Dir(ancestor) {
					break
				}
			}
		}
		cmd.Path = "/usr/bin/sandbox-exec"
		cmd.Args = append([]string{cmd.Path, "-p", profile}, args...)
	case "linux":
		binary, err := bubblewrapBinary()
		if err != nil {
			return fmt.Errorf("operator credential confinement requires bubblewrap: %w", err)
		}
		cmd.Path = binary
		cmd.Args, err = bwrapFilesystemArgs(binary, filepath.Dir(path), directory, socketDirectories)
		if err != nil {
			return err
		}
		grants := allowedWorkerSockets()
		for _, socket := range grants {
			cmd.Args = append(cmd.Args, "--ro-bind", socket, socket)
		}
		if !bootstrap {
			args, err = supervisedWorkerArgs(args, grants)
			if err != nil {
				return err
			}
		}
		cmd.Args = append(cmd.Args, "--")
		cmd.Args = append(cmd.Args, args...)
	default:
		return fmt.Errorf("operator credential confinement is unavailable on %s", runtime.GOOS)
	}
	return nil
}

func bwrapFilesystemArgs(binary, credentialDir, canonicalDir string, socketDirectories []string) ([]string, error) {
	// Keep host process roots and descriptors out of the worker's proc
	// filesystem as well as hiding the credential's ordinary pathname.
	args := []string{binary, "--die-with-parent", "--unshare-user", "--unshare-pid", "--bind", "/", "/", "--dev-bind", "/dev", "/dev", "--proc", "/proc", "--tmpfs", canonicalDir}
	for _, socketDirectory := range socketDirectories {
		// Mask existing socket directories without mutating the host. Inherited
		// tmux paths may belong to another platform or an arbitrary owner.
		// The socket supervisor also denies sockets created after launch.
		info, err := os.Stat(socketDirectory)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("worker tmux socket exclusion: %w", err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("worker tmux socket exclusion: not a directory: %s", socketDirectory)
		}
		args = append(args, "--tmpfs", socketDirectory)
	}

	if operatorSocketNeedsFallback(credentialDir) || operatorSocketNeedsFallback(canonicalDir) {
		if _, err := ensureOperatorSocketFallbackDir(); err != nil {
			return nil, err
		}
	}
	// Install these masks after tmux masks, which can cover a parent directory.
	for _, fallbackDir := range operatorSocketFallbackDirectories() {
		if fallbackDir == canonicalDir {
			continue
		}
		info, err := os.Lstat(fallbackDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("operator socket directory exclusion: %w", err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("operator socket directory exclusion: not a directory: %s", fallbackDir)
		}
		// Hide the host socket and prevent the worker from creating its own.
		args = append(args, "--tmpfs", fallbackDir, "--remount-ro", fallbackDir)
	}
	return args, nil
}

// Resolve the confinement tool independently of a provider's restricted PATH.
// Prefer the system installation over a similarly named provider executable.
func bubblewrapBinary() (string, error) {
	for _, path := range []string{"/usr/bin/bwrap", "/bin/bwrap"} {
		if binary, err := exec.LookPath(path); err == nil {
			return binary, nil
		}
	}
	return exec.LookPath("bwrap")
}

func scrub(env []string, path string) []string {
	result := make([]string, 0, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		// The path of the owner's tmux server is for the launch rules only.
		if strings.EqualFold(key, DeniedTmuxSocketEnv) {
			continue
		}
		if !ok || strings.HasPrefix(strings.ToUpper(key), "MARSHAL_OPERATOR_") || strings.Contains(value, path) || strings.Contains(value, filepath.Dir(path)) {
			continue
		}
		result = append(result, entry)
	}
	return result
}

// CommandInDir prepares an argv whose working directory is set by the program
// that starts it. Call cleanup if that start fails; the command cleans up
// after itself when it ends.
func CommandInDir(command []string, dir string, env []string, wrapDir func(string, []string) []string, unset ...string) ([]string, func(), error) {
	path, err := CredentialPath()
	if err != nil {
		return nil, nil, err
	}
	if len(command) == 0 {
		command = []string{"/bin/sh"}
	} else if len(command) == 1 {
		command = []string{"/bin/sh", "-c", command[0]}
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	if !OSConfinement {
		if wrapDir != nil {
			command = wrapDir(dir, command)
		}
		return append([]string{executable, environmentArg, path}, command...), func() {}, nil
	}
	bootstrap := socketSandboxCommand(command)
	if bootstrap {
		binary, err := bubblewrapBinary()
		if err != nil {
			return nil, nil, err
		}
		// The environment helper must execute the same trusted bootstrap
		// that was recognized above, even if its PATH alias is later replaced.
		command = append([]string{binary}, command[1:]...)
	}
	effectiveEnv := append(os.Environ(), env...)
	for _, key := range unset {
		effectiveEnv = append(effectiveEnv, key+"=")
	}
	command, rules, temp, err := codexOuterSandbox(runtime.GOOS, command, workerenv.ChildEnv(effectiveEnv).Set, dir)
	if err != nil {
		return nil, nil, err
	}
	relay := relayForCodexRules(rules, command)
	if wrapDir != nil {
		command = wrapDir(dir, command)
	}
	cmd := exec.Command(executable, append([]string{environmentArg, path}, command...)...)
	cleanup := codexScratchCleanup(temp)
	if err := prepareCommand(cmd, path, bootstrap, rules, relay); err != nil {
		cleanup()
		return nil, nil, err
	}
	if temp != "" {
		// The command can outlive this caller. Use -p so the cleanup shell
		// ignores functions from its environment.
		cmd.Args = append([]string{"/bin/sh", "-pc", `
scratch=$1
shift
trap '/bin/rm -rf -- "$scratch"' EXIT
trap 'exit 129' HUP
trap 'exit 143' TERM
"$@"
`, "codex-scratch", temp}, cmd.Args...)
	}
	return cmd.Args, cleanup, nil
}

// tmuxSocketDirectories covers the standard per-user locations and the servers
// around this process and around the terminal that started the host. It is not
// a general broker socket allowlist.
func tmuxSocketDirectories() []string {
	uid := strconv.Itoa(os.Getuid())
	roots := []string{"/tmp", "/var/tmp", os.TempDir(), os.Getenv("TMUX_TMPDIR")}
	seen := map[string]bool{}
	var result []string
	add := func(path string) {
		if canonical, err := filepath.EvalSymlinks(path); err == nil {
			path = canonical
		}
		if filepath.IsAbs(path) && !seen[path] {
			seen[path] = true
			result = append(result, path)
		}
	}
	for _, root := range roots {
		if root != "" {
			add(filepath.Join(root, "tmux-"+uid))
			add(filepath.Join(root, statepath.Name+"-tmux-"+uid, "tmux-"+uid))
		}
	}
	if socket, _, ok := strings.Cut(os.Getenv("TMUX"), ","); ok && filepath.IsAbs(socket) {
		add(filepath.Dir(socket))
	}
	if socket := os.Getenv(DeniedTmuxSocketEnv); filepath.IsAbs(socket) {
		add(filepath.Dir(socket))
	}
	return result
}
