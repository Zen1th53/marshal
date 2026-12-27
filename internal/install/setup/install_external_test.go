//go:build external && unix

package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// playedCurl stands in for curl: it makes the release itself and reaches no
// network. BAD=1 gives a wrong checksum.
const playedCurl = `#!/bin/sh
out=""; address=""
while [ $# -gt 0 ]; do
    case "$1" in
        -o) out="$2"; shift ;;
        https://*) address="$1" ;;
    esac
    shift
done
case "$address" in
    */releases/latest) echo '{"tag_name": "v2.0.0"}' ;;
    *.tar.gz)
        printf 'the new program' >"$PLAY/marshal"
        tar -czf "$out" -C "$PLAY" marshal
        cp "$out" "$PLAY/${address##*/}" ;;
    */checksums.txt)
        cd "$PLAY"
        if command -v sha256sum >/dev/null 2>&1; then sha256sum *.tar.gz >"$out"; else shasum -a 256 *.tar.gz >"$out"; fi
        if [ -n "${BAD:-}" ]; then sed 's/^......../00000000/' "$out" >"$out.2"; mv "$out.2" "$out"; fi ;;
    *) exit 22 ;;
esac
`

// needed are the only real programs that the script and the played curl get.
var needed = strings.Fields("sh uname tar gzip sha256sum shasum perl mktemp cat cp chmod mv mkdir rm sed awk head grep id")

// installed runs install.sh in a home folder of its own. The programs it looks for
// are played too, so the outcome does not depend on this computer. Each notes its
// call in the file "called" of the home folder.
func installed(t *testing.T, home string, played []string, more ...string) (string, error) {
	t.Helper()
	return runInstaller(t, home, played, nil, more...)
}

func runInstaller(t *testing.T, home string, played, args []string, more ...string) (string, error) {
	t.Helper()
	tools, play := t.TempDir(), t.TempDir()
	programs := map[string]string{"curl": playedCurl}
	for _, name := range played {
		programs[name] = "#!/bin/sh\necho \"${0##*/} $*\" >>\"$HOME/called\"\necho \"${NODE:-v22.1.0}\"\n"
	}
	for name, script := range programs {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range needed {
		if real, err := exec.LookPath(name); err == nil {
			if err := os.Symlink(real, filepath.Join(tools, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	script, err := filepath.Abs("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	run := exec.Command("/bin/sh", append([]string{script}, args...)...)
	run.Dir = home
	// Without SHELL a bash that runs as sh would name the shell of whoever runs the test.
	run.Env = append([]string{"PATH=" + tools, "HOME=" + home, "PLAY=" + play, "SHELL=/bin/sh"}, more...)
	out, err := run.CombinedOutput()
	t.Logf("%s", out)
	return string(out), err
}

func content(home, name string) string {
	data, _ := os.ReadFile(filepath.Join(home, name))
	return string(data)
}

func TestInstallScript(t *testing.T) {
	home := t.TempDir()
	all := []string{"git", "claude", "node", "npm"}
	for range 2 { // the second time the line is there already
		out, err := installed(t, home, all)
		if err != nil || content(home, ".local/bin/marshal") != "the new program" || strings.Contains(out, "Still to do") {
			t.Errorf("error %v", err)
		}
	}
	want := "\n# Added by the Marshal installer\nexport PATH=\"" + home + "/.local/bin:$PATH\"\n"
	if got := content(home, ".profile"); got != want {
		t.Errorf(".profile holds %q", got)
	}
}

func TestInstallScriptDryRun(t *testing.T) {
	home := t.TempDir()
	out, err := runInstaller(t, home, []string{"git"}, []string{"--dry-run"}, "MARSHAL_VERSION=v2.0.0")
	if err != nil || !strings.Contains(out, "marshal_2.0.0_") || !strings.Contains(out, home+"/.local/bin/marshal") || !strings.Contains(out, home+"/.profile") {
		t.Errorf("missing installation preview: %v", err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Errorf("home after dry run: %v, %v", files, err)
	}
}

func TestInstallScriptRefusesAWrongChecksum(t *testing.T) {
	home := t.TempDir()
	if _, err := installed(t, home, []string{"git"}, "BAD=1"); err == nil {
		t.Error("no error")
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Errorf("it left %v", left)
	}
}

func TestInstallScriptStartFiles(t *testing.T) {
	for shell, file := range map[string]string{"/bin/zsh": ".zshrc", "/usr/bin/fish": ".config/fish/conf.d/marshal.fish"} {
		home := t.TempDir()
		installed(t, home, []string{"git"}, "SHELL="+shell)
		if !strings.Contains(content(home, file), home+"/.local/bin") {
			t.Errorf("%s: %s holds %q", shell, file, content(home, file))
		}
	}
}

// A real shell of the user, started anew, has to know marshal.
func TestInstallScriptNewTerminalKnowsMarshal(t *testing.T) {
	bash := []string{"-i", "-c"}
	if runtime.GOOS == "darwin" {
		bash = []string{"-l", "-c"}
	}
	for name, args := range map[string][]string{"sh": {"-l", "-c"}, "bash": bash, "zsh": {"-i", "-c"}, "fish": {"-c"}} {
		t.Run(name, func(t *testing.T) {
			shell, err := exec.LookPath(name)
			if err != nil {
				t.Skip("it is not on this computer")
			}
			home := t.TempDir()
			if _, err := installed(t, home, []string{"git"}, "SHELL="+shell); err != nil {
				t.Fatal(err)
			}
			run := exec.Command(shell, append(args, "command -v marshal")...)
			run.Dir = home
			run.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
			out, err := run.Output()
			// The start files of the system may have said something before.
			if !strings.HasSuffix("\n"+strings.TrimSpace(string(out)), "\n"+home+"/.local/bin/marshal") {
				t.Errorf("it finds %q, error %v", out, err)
			}
		})
	}
}

func TestInstallScriptLeavesTheStartFileAlone(t *testing.T) {
	home := t.TempDir()
	out, err := installed(t, home, []string{"git"}, "SHELL=/bin/zsh", "MARSHAL_NO_MODIFY_PATH=1")
	if err != nil || content(home, ".zshrc") != "" {
		t.Errorf("the start file was not left alone, error %v", err)
	}
	if !strings.Contains(out, "add this line to "+home+"/.zshrc: export PATH=\""+home+"/.local/bin:$PATH\"") {
		t.Error("the line to add is not named")
	}
	if !strings.Contains(out, "cd your-project && '"+home+"/.local/bin/marshal'") {
		t.Error("the start command does not work without the PATH")
	}
}

// The folder has a $, so no line can be written for it, and it is relative.
func TestInstallScriptOddFolder(t *testing.T) {
	home := t.TempDir()
	out, err := installed(t, home, []string{"git"}, "MARSHAL_INSTALL_DIR=a $b")
	if err != nil || content(home, "a $b/marshal") != "the new program" || content(home, ".profile") != "" {
		t.Errorf("error %v", err)
	}
	if !strings.Contains(out, "/a $b/marshal'") || strings.Contains(out, "&& 'a $b") {
		t.Error("the start command is not the whole path")
	}
}

func TestInstallScriptBashOnMacOS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	installed(t, home, []string{"git"}, "SHELL=/bin/bash")
	if !strings.Contains(content(home, ".profile"), home+"/.local/bin") || content(home, ".bash_profile") != "" {
		t.Error("a new .bash_profile would hide .profile")
	}
}

func TestInstallScriptNamesWhatIsMissing(t *testing.T) {
	out, err := installed(t, t.TempDir(), []string{"git"})
	if err != nil || !strings.Contains(out, "one is enough") {
		t.Errorf("without an engine: error %v", err)
	}
	out, err = installed(t, t.TempDir(), []string{"git", "codex", "node"})
	if err != nil || !strings.Contains(out, "Node.js 22") {
		t.Errorf("without npm: error %v", err)
	}
	out, err = installed(t, t.TempDir(), nil)
	if err == nil || !strings.Contains(out, "Git is missing") {
		t.Errorf("without git: error %v", err)
	}
}

// What is missing is named with a way to get it, and nothing is installed.
func TestInstallScriptInstallsNothingElse(t *testing.T) {
	home := t.TempDir()
	out, err := installed(t, home, []string{"apt-get", "brew", "sudo", "codex", "node", "npm"}, "NODE=v20.9.0")
	way := "apt-get install git"
	if runtime.GOOS == "darwin" {
		way = "brew install git"
	}
	if err == nil || !strings.Contains(out, way) || !strings.Contains(out, "Node.js 22") {
		t.Errorf("error %v", err)
	}
	if got := content(home, "called"); got != "node --version\n" {
		t.Errorf("it called %q", got)
	}
}

func TestInstallerRejectsInvalidDestinations(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "bin", "marshal")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"MARSHAL_VERSION=../v2", "MARSHAL_INSTALL_DIR=bin", "MARSHAL_CLOUD_ENDPOINT=off"} {
		if _, err := installed(t, home, []string{"git"}, setting); err == nil {
			t.Error("accepted", setting)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("unexpected installation")
	}
}
