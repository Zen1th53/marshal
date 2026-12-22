package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/codexconfig"
)

// A project that Codex trusts brings its own .codex/config.toml, which goes over
// the owner's. Marshal trusts the project for the sake of its rule against
// commands as root, so it names the sandbox itself in the launch options, which go
// over both. What it names comes from the owner's own configuration.

// codexSystemConfig is the configuration of the whole computer. The owner's own
// goes over it.
const codexSystemConfig = "/etc/codex/config.toml"

// codexOwn is what the owner's own configuration says about the sandbox and the
// approvals. An empty mode or approval means that it says nothing.
type codexOwn struct {
	mode     string // a value of sandbox_mode
	profile  string // a permission profile of the owner's own, instead of a mode
	approval string // the value as TOML
	roots    []string

	network, noTmpdir, noSlashTmp bool

	trusts    bool     // some project is trusted
	untrusted []string // the projects that are marked as not trusted
}

var errCodexFolders = &HostRefusal{Reason: "Your Codex configuration cannot be read by Marshal, and naming more folders would replace the writable folders in it. Open the conversation without more folders, or add the folder there."}

// readCodexOwn reads the configuration files that Codex will use for this launch.
func readCodexOwn(l *HostLaunch) (own codexOwn, err error) {
	home, err := providerspec.Must("codex").StateDirIn(providerspec.EnvSlice(l.Env), l.dir)
	if err != nil {
		return own, err
	}
	for _, file := range []string{codexSystemConfig, filepath.Join(home, "config.toml")} {
		text, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return own, err
		}
		config, err := codexconfig.Parse(string(text))
		if err != nil {
			return own, err
		}
		if err := own.add(config, filepath.Dir(file)); err != nil {
			return own, err
		}
	}
	return own, nil
}

// add puts one file over the ones before it.
func (own *codexOwn) add(config map[string]any, dir string) error {
	if _, old := config["profile"]; old {
		return errors.New("a selected profile") // it can set all of this elsewhere
	}
	if v, set := config["sandbox_mode"]; set {
		mode, _ := v.(string)
		if !slices.Contains([]string{"read-only", "workspace-write", "danger-full-access"}, mode) {
			return errors.New("an unknown sandbox_mode")
		}
		own.mode, own.profile = mode, ""
	}
	if v, set := config["default_permissions"]; set {
		name, _ := v.(string)
		if name == "" {
			return errors.New("an unknown default_permissions")
		}
		own.mode, own.profile = map[string]string{":read-only": "read-only", ":workspace": "workspace-write", ":danger-full-access": "danger-full-access"}[name], ""
		if own.mode == "" {
			own.profile = name
		}
	}
	if v, set := config["approval_policy"]; set {
		own.approval = codexconfig.Format(v)
	}
	if v, set := config["projects"]; set {
		projects, _ := v.(map[string]any)
		for folder, p := range projects {
			switch project, _ := p.(map[string]any); project["trust_level"] {
			case "trusted":
				own.trusts = true
			case "untrusted":
				own.untrusted = append(own.untrusted, folder)
			}
		}
	}
	v, set := config["sandbox_workspace_write"]
	if !set {
		return nil
	}
	details, ok := v.(map[string]any)
	for key, to := range map[string]*bool{"network_access": &own.network, "exclude_tmpdir_env_var": &own.noTmpdir, "exclude_slash_tmp": &own.noSlashTmp} {
		if v, set := details[key]; set && ok {
			*to, ok = v.(bool)
		}
	}
	if v, set := details["writable_roots"]; set && ok {
		var list []any
		list, ok = v.([]any)
		own.roots = nil
		for _, v := range list {
			root, text := v.(string)
			ok = ok && text && root != ""
			own.roots = append(own.roots, codexFolder(root, dir))
		}
	}
	if !ok {
		return errors.New("an unknown sandbox_workspace_write")
	}
	return nil
}

// codexFolder names a folder of a configuration file in full. As a launch option
// the same words would count from the folder of the conversation.
func codexFolder(name, dir string) string {
	if rest, ok := strings.CutPrefix(name, "~"); ok && (rest == "" || rest[0] == '/') {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(name) {
		return filepath.Join(dir, name)
	}
	return name
}

func (own codexOwn) writableRoots(more []string) string {
	list := []any{}
	for _, folder := range slices.Concat(own.roots, more) {
		list = append(list, folder)
	}
	return "sandbox_workspace_write.writable_roots=" + codexconfig.Format(list)
}

// pinCodexSandbox names the whole sandbox in the launch options, so that no file
// of the project decides it. A conversation of the owner is never wider than its
// folder with the owner's additions, and read-only where his configuration is. The
// free Marshal has what his configuration says. trust is the option that makes
// Codex read the project's files, or empty; the one to use comes back.
func pinCodexSandbox(l *HostLaunch, trust string) (string, error) {
	own, err := readCodexOwn(l)
	given := codexSetting(l.Args, "sandbox_mode", "-s", "--sandbox")
	mode := "workspace-write"
	switch {
	case l.Free && err == nil && trust == "" && !own.trusts:
		return "", nil // Codex reads no file of the project
	case l.Free && (err != nil || own.profile != ""):
		// Codex knows what is meant, but the project's file could add to it.
		if l.note != nil {
			l.note("Codex does not read this project's own .codex folder in this chat: Marshal cannot hold your Codex permission settings against a file there. Marshal's block on sudo in Codex is part of that folder, so decline a sudo prompt.")
		}
		approval := own.approval
		if err == nil && approval == "" && trust != "" {
			approval = `"on-request"` // as for a trusted project
		}
		pinCodexApproval(l, approval)
		return codexDistrust(l.root, l.dir), nil
	case l.Free:
		approval := `"on-request"` // what Codex takes for a trusted project
		if own.approval != "" {
			approval = own.approval
		}
		if trust == "" {
			// Whether the owner trusts this project is Codex's to find out. It
			// asks more in one he marked as not trusted, and that is left so.
			mode = "read-only"
			if slices.Contains(own.untrusted, l.root) {
				approval = own.approval
			}
		}
		pinCodexApproval(l, approval)
		if own.mode != "" {
			mode = own.mode
		}
		if len(given) > 0 {
			mode = given[len(given)-1]
		}
	case len(given) > 0:
		// The owner chose it for this conversation.
		if given[len(given)-1] == "read-only" {
			mode = "read-only"
		}
		if err != nil {
			if len(l.Folders) > 0 {
				return "", errCodexFolders
			}
			own = codexOwn{noTmpdir: true, noSlashTmp: true}
		}
	case err != nil:
		return "", &HostRefusal{Reason: "Marshal cannot read your Codex configuration, so it cannot keep to the sandbox you set there. " + codexNameTheSandbox(l)}
	case own.profile != "":
		return "", &HostRefusal{Reason: fmt.Sprintf("Your Codex configuration uses the permission profile %q, which Marshal cannot hold against a file of the project. ", chattransport.OneLine(own.profile, 80)) + codexNameTheSandbox(l)}
	case own.mode == "read-only":
		mode = own.mode
	}
	for _, setting := range []string{
		fmt.Sprintf("sandbox_mode=%q", mode),
		fmt.Sprintf("sandbox_workspace_write.network_access=%t", own.network),
		own.writableRoots(l.Folders),
		fmt.Sprintf("sandbox_workspace_write.exclude_tmpdir_env_var=%t", own.noTmpdir),
		fmt.Sprintf("sandbox_workspace_write.exclude_slash_tmp=%t", own.noSlashTmp),
	} {
		l.Args = append(l.Args, "-c", setting)
	}
	return trust, nil
}

func pinCodexApproval(l *HostLaunch, approval string) {
	if approval != "" && len(codexSetting(l.Args, "approval_policy", "-a", "--ask-for-approval")) == 0 {
		l.Args = append(l.Args, "-c", "approval_policy="+approval)
	}
}

// codexNameTheSandbox is the way on after a refusal. Launch settings are only for
// a new conversation.
func codexNameTheSandbox(l *HostLaunch) string {
	if l.ProviderSession != "" {
		return "So this conversation cannot go on with that configuration. A new one opens when you name the sandbox: /codex sandbox read-only or /codex sandbox workspace-write."
	}
	return "Name the sandbox for this conversation: /codex sandbox read-only or /codex sandbox workspace-write."
}

// codexDistrust makes Codex leave the files of the project alone in one process,
// also where the owner's configuration trusts a folder around it.
func codexDistrust(folders ...string) string {
	projects := map[string]any{}
	for _, folder := range folders {
		real, err := filepath.EvalSymlinks(folder)
		if err != nil {
			real = folder
		}
		for _, at := range []string{folder, real} {
			for ; ; at = filepath.Dir(at) {
				projects[at] = map[string]any{"trust_level": "untrusted"}
				if at == filepath.Dir(at) {
					break
				}
			}
		}
	}
	return "projects=" + codexconfig.Format(projects)
}
