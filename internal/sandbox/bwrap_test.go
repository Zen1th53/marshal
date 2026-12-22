package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestBwrapExecutesInsideWritableWorktree(t *testing.T) {
	binary, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap unavailable")
	}
	backend := NewBwrap(binary)
	if capability := backend.Probe(context.Background()); !capability.Available {
		t.Skip(capability.Reason)
	}
	worktree := t.TempDir()
	spec, err := backend.Wrap(model.SandboxRequest{Worktree: worktree, NetworkAllowed: false}, []string{"/bin/sh", "-c", "printf proof > runtime-proof"})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(spec.Path, spec.Args...)
	command.Env = spec.Env
	command.Dir = spec.Dir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("bwrap: %v: %s", err, output)
	}
	data, err := os.ReadFile(filepath.Join(worktree, "runtime-proof"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "proof" {
		t.Fatalf("proof = %q", data)
	}
}

func TestWrapBindsOnlyDeclaredWritablePathsAndDeniesNetwork(t *testing.T) {
	worktree := t.TempDir()
	scratch := t.TempDir()
	tool := filepath.Join(t.TempDir(), "provider-bin")
	if err := os.WriteFile(tool, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitMetadata := t.TempDir()
	backend := NewBwrap("/sbin/bwrap")
	spec, err := backend.Wrap(model.SandboxRequest{
		Worktree:     worktree,
		WritableDirs: []string{scratch},
		ReadOnlyBinds: []model.Bind{
			{Source: tool, Target: "/home/marshal/bin/provider"},
			{Source: gitMetadata, Target: gitMetadata},
		},
		NetworkAllowed: false,
	}, []string{"/usr/bin/codex", "exec"})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Isolation.Level != model.IsolationBwrap || spec.Isolation.Network {
		t.Fatalf("isolation = %#v", spec.Isolation)
	}
	for _, required := range []string{
		"--unshare-net", "--unshare-pid", "--tmpfs", "/tmp",
		"/home/marshal/bin/provider",
		"--bind", worktree, worktree, "--bind", scratch, scratch,
		"--ro-bind", tool, "/home/marshal/bin/provider", "--", "/usr/bin/codex", "exec",
		gitMetadata,
	} {
		if !slices.Contains(spec.Args, required) {
			t.Fatalf("args missing %q: %#v", required, spec.Args)
		}
	}
	if slices.Contains(spec.Args, ".marshal/runtime.sock") {
		t.Fatalf("runtime socket exposed: %#v", spec.Args)
	}
	toolTarget := slices.Index(spec.Args, "/home/marshal/bin/provider")
	if toolTarget < 2 || spec.Args[toolTarget-2] != "--ro-bind" {
		t.Fatalf("provider executable target is not read-only bound: %#v", spec.Args)
	}
}

func TestWrapRejectsNativeProviderCredentialsAndInstructions(t *testing.T) {
	worktree := t.TempDir()
	backend := NewBwrap("/sbin/bwrap")
	for _, target := range []string{
		"/home/marshal/.codex/auth.json",
		"/home/marshal/.claude/CLAUDE.md",
		"/home/marshal/.config/opencode/config.json",
	} {
		source := filepath.Join(t.TempDir(), filepath.Base(target))
		if err := os.WriteFile(source, []byte("unmanaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := backend.Wrap(model.SandboxRequest{Worktree: worktree, ReadOnlyBinds: []model.Bind{{Source: source, Target: target}}}, []string{"/bin/true"}); err == nil {
			t.Fatalf("credential or native instruction bind accepted: %s", target)
		}
	}
}

func TestWrapRejectsResolvedCredentialBindSource(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(source, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "ordinary-file")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	request := model.SandboxRequest{Worktree: t.TempDir(), ReadOnlyBinds: []model.Bind{{Source: alias, Target: "/home/marshal/ordinary-file"}}}
	if _, err := NewBwrap("/sbin/bwrap").Wrap(request, []string{"/bin/true"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("credential bind error = %v", err)
	}
}

func TestChooseIsolationNeverSilentlyDropsNetworkDenialOrStrongRisk(t *testing.T) {
	unavailable := model.IsolationCapability{Level: model.IsolationProcessOnly, Available: false, Reason: "missing"}
	tests := []struct {
		name           string
		risk           model.Risk
		networkAllowed bool
		wantLevel      model.IsolationLevel
		wantErr        bool
	}{
		// Every unavailable-bwrap case must fail closed, regardless of risk
		// or network.
		{name: "low risk network allowed", risk: model.R1, networkAllowed: true, wantLevel: model.IsolationBlocked, wantErr: true},
		{name: "low risk network denied", risk: model.R1, networkAllowed: false, wantLevel: model.IsolationBlocked, wantErr: true},
		{name: "zero risk", risk: model.R0, networkAllowed: false, wantLevel: model.IsolationBlocked, wantErr: true},
		{name: "high risk", risk: model.R2, networkAllowed: true, wantLevel: model.IsolationBlocked, wantErr: true},
		{name: "critical risk", risk: model.R3, networkAllowed: true, wantLevel: model.IsolationBlocked, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ChooseIsolation(unavailable, tt.risk, tt.networkAllowed)
			if (err != nil) != tt.wantErr || got.Level != tt.wantLevel {
				t.Fatalf("got=%#v err=%v", got, err)
			}
		})
	}
}

func TestProbeExecutesNamespaceShapeNotOnlyVersion(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "bwrap")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + argsFile + "\"\nexit 0\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	backend := NewBwrap(fake)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	capability := backend.Probe(ctx)
	if !capability.Available || capability.Level != model.IsolationBwrap {
		t.Fatalf("capability = %#v", capability)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := string(data)
	for _, required := range []string{"--unshare-pid", "--ro-bind", "/usr/bin/true"} {
		if !strings.Contains(args, required) {
			t.Fatalf("probe args missing %q: %s", required, args)
		}
	}
}

func TestWrapRejectsMissingPathsAndCommand(t *testing.T) {
	backend := NewBwrap("/sbin/bwrap")
	if _, err := backend.Wrap(model.SandboxRequest{Worktree: "/missing"}, []string{"true"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("missing worktree error = %v", err)
	}
	if _, err := backend.Wrap(model.SandboxRequest{Worktree: t.TempDir()}, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("empty command error = %v", err)
	}
}

func TestWrapRejectsForbiddenCredentialBinds(t *testing.T) {
	backend := NewBwrap("/sbin/bwrap")
	worktree := t.TempDir()
	for _, forbidden := range []string{
		"/home/user/.ssh/id_rsa",
		"/home/user/.aws/credentials",
		"/home/user/.netrc",
		"/home/user/.gnupg/secring.gpg",
		"/home/user/.kube/config",
		"/home/user/.docker/config.json",
		"/home/user/.vault-token",
		"/home/user/.git-credentials",
		"/home/user/.marshal-operator",
		"/home/user/.marshal-operator/credential",
		"/home/user/.marshal-operator/operator.sock",
	} {
		_, err := backend.Wrap(model.SandboxRequest{
			Worktree: worktree,
			ReadOnlyBinds: []model.Bind{
				{Source: forbidden, Target: "/home/marshal/stolen"},
			},
		}, []string{"true"})
		if err == nil || !errors.Is(err, model.ErrInvalid) {
			t.Errorf("expected ErrInvalid for forbidden bind %s, got %v", forbidden, err)
		}
	}
}

func TestHoneypotHomeMountOutsideWorktree(t *testing.T) {
	worktree, home := t.TempDir(), t.TempDir()
	spec, err := NewBwrap("bwrap").Wrap(model.SandboxRequest{Worktree: worktree, ScratchHome: home, ExtraEnv: []string{"GITHUB_TOKEN=synthetic"}}, []string{"/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(spec.Args, " ")
	if !strings.Contains(joined, "--bind "+home+" /home/marshal") || !strings.Contains(joined, "--setenv GITHUB_TOKEN synthetic") {
		t.Fatalf("missing home or env: %s", joined)
	}
	if err := os.Mkdir(filepath.Join(worktree, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBwrap("bwrap").Wrap(model.SandboxRequest{Worktree: worktree, ScratchHome: filepath.Join(worktree, "home")}, []string{"/bin/true"}); err == nil {
		t.Fatal("repository HOME accepted")
	}
}

func TestReadOnlyCheckSourceCannotBeOverlaidWritable(t *testing.T) {
	tree := t.TempDir()
	backend := NewBwrap("bwrap")
	spec, err := backend.Wrap(model.SandboxRequest{Worktree: tree, ReadOnlyWorktree: true, WritableTmpfs: []string{"/tmp/marshal-build"}}, []string{"/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for i := 0; i+2 < len(spec.Args); i++ {
		if spec.Args[i] == "--ro-bind" && spec.Args[i+1] == tree && spec.Args[i+2] == tree {
			found = true
		}
	}
	if !found {
		t.Fatal("tested source is not read-only")
	}
	for _, request := range []model.SandboxRequest{
		{Worktree: tree, ReadOnlyWorktree: true, WritableDirs: []string{tree}},
		{Worktree: tree, ReadOnlyWorktree: true, WritableTmpfs: []string{tree}},
	} {
		if _, err := backend.Wrap(request, []string{"/bin/true"}); err == nil {
			t.Fatal("writable overlay accepted")
		}
	}
}

// A read-only project shows nothing of the hidden folder but the named ones, also
// when a file appears in it later.
func TestHiddenFolderOfAReadOnlyProject(t *testing.T) {
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hidden, shown := filepath.Join(tree, ".state"), filepath.Join(tree, ".state", "plans")
	if err := os.MkdirAll(shown, 0o700); err != nil {
		t.Fatal(err)
	}
	request := model.SandboxRequest{Worktree: tree, ReadOnlyWorktree: true, HiddenDir: ".state", ShownDirs: []string{"plans", "missing"}}
	spec, err := NewBwrap("bwrap").Wrap(request, []string{"/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"--ro-bind", tree, tree, "--tmpfs", hidden, "--ro-bind", shown, shown, "--remount-ro", hidden}, " ")
	if !strings.Contains(strings.Join(spec.Args, " "), want) {
		t.Fatalf("%q lacks %q", spec.Args, want)
	}
	request.HiddenDir = "gone"
	if _, err := NewBwrap("bwrap").Wrap(request, []string{"/bin/true"}); err == nil {
		t.Fatal("started without hiding anything")
	}
}
