package workerlaunch

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestScrubOperatorAuthority(t *testing.T) {
	path := "/private/operator/credential"
	got := scrub([]string{"PATH=/bin", "MARSHAL_OPERATOR_TOKEN=secret", "marshal_operator_file=secret", "OTHER=" + path, "DIR=/private/operator", "OK=value"}, path)
	if strings.Join(got, "\n") != "PATH=/bin\nOK=value" {
		t.Fatalf("authority in environment: %v", got)
	}
}

func TestCredentialDescriptorRefused(t *testing.T) {
	path := filepath.Join(credentialDirectory(t), "credential")
	if err := os.WriteFile(path, []byte("canary"), 0600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for _, stream := range []string{"extra", "stdin", "stdout", "stderr"} {
		t.Run(stream, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", "exit 0")
			switch stream {
			case "extra":
				cmd.ExtraFiles = []*os.File{held}
			case "stdin":
				cmd.Stdin = held
			case "stdout":
				cmd.Stdout = held
			case "stderr":
				cmd.Stderr = held
			}
			if _, err := prepare(cmd, path); err == nil {
				t.Fatal("credential descriptor accepted")
			}
		})
	}
}

func TestUnsafeCredentialRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credential")
	if err := os.Symlink(filepath.Join(dir, "missing"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(exec.Command("/bin/true"), path); err == nil {
		t.Fatal("credential alias accepted")
	}
}

func TestConnectedBrokerDescriptorsRefused(t *testing.T) {
	directory := tmuxshim.SocketDir(t)
	listener, err := net.Listen("unix", filepath.Join(directory, "broker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	connection, err := net.Dial("unix", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	held, err := connection.(*net.UnixConn).File()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for _, stream := range []string{"extra", "stdin", "stdout", "stderr"} {
		t.Run(stream, func(t *testing.T) {
			cmd := exec.Command("/bin/true")
			switch stream {
			case "extra":
				cmd.ExtraFiles = []*os.File{held}
			case "stdin":
				cmd.Stdin = held
			case "stdout":
				cmd.Stdout = held
			case "stderr":
				cmd.Stderr = held
			}
			if _, err := prepare(cmd, filepath.Join(directory, "credential")); err == nil || !strings.Contains(err.Error(), "socket descriptor refused") {
				t.Fatalf("connected host broker descriptor accepted: %v", err)
			}
		})
	}
}

func TestWorkerCannotReadCredential(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	path := filepath.Join(credentialDirectory(t), "credential")
	const secret = "credential-canary-529bcaaa"
	if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	visible := filepath.Join(t.TempDir(), "visible")
	if err := os.WriteFile(visible, []byte("public-canary"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `head -c 1 /dev/zero >/dev/null || exit 72; cat "$2" || exit 73; if cat "$1" 2>/dev/null; then exit 71; fi; for root in /proc/[0-9]*/root; do if cat "$root$1" 2>/dev/null; then exit 74; fi; done; env; for fd in /proc/self/fd/* /proc/[0-9]*/fd/*; do [ -f "$fd" ] && head -c 4096 "$fd" 2>/dev/null; done; exit 0`, "worker", path, visible)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "MARSHAL_OPERATOR_TOKEN=" + secret, "OTHER_PATH=" + path}
	if _, err := prepare(cmd, path); err != nil {
		t.Fatal(err)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("confinement failed: %v: %s", err, output)
	}
	if !strings.Contains(string(output), "public-canary") {
		t.Fatal("worker did not exercise normal file reads")
	}
	if strings.Contains(string(output), secret) || strings.Contains(string(output), "OTHER_PATH=") {
		t.Fatalf("credential leaked: %s", output)
	}
}

func TestOperatorProofAuthorizes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	credential, err := EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	secret, err := ReadOperator()
	if err != nil {
		t.Fatal(err)
	}
	if !credential.Authorizes("Bearer "+secret) || credential.Authorizes("") || credential.Authorizes("Bearer wrong") {
		t.Fatal("operator authentication failed")
	}
	again, err := EnsureOperator(t.Context())
	if err != nil || !again.Authorizes("Bearer "+secret) {
		t.Fatalf("credential changed on restart: %v", err)
	}
}

func TestTmuxEnvironmentScrubsServerAuthority(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	path, _ := CredentialPath()
	t.Setenv("MARSHAL_OPERATOR_TOKEN", "stale-server-secret")
	command, _, err := CommandInDir([]string{"/bin/sh", "-c", `test -z "$MARSHAL_OPERATOR_TOKEN" && test -z "$OTHER_PATH" && { [ "$2" = false ] || ! cat "$1" 2>/dev/null; }`, "worker", path, strconv.FormatBool(OSConfinement)}, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = append(os.Environ(), "OTHER_PATH="+path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tmux boundary: %v: %s", err, output)
	}
}

func TestHardLinkedCredentialRefused(t *testing.T) {
	path := filepath.Join(credentialDirectory(t), "credential")
	if err := os.WriteFile(path, []byte("canary"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, path+"-alias"); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(exec.Command("/bin/sh", "-c", "exit 0"), path); err == nil {
		t.Fatal("credential with an accessible alias accepted")
	}
}

func credentialDirectory(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWorkerLaunchedBeforeCredentialCreationCannotReadIt(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	path := filepath.Join(credentialDirectory(t), "credential")
	cmd := exec.Command("/bin/sh", "-c", `echo ready; read answer; if cat "$1" 2>/dev/null; then exit 71; fi`, "worker", path)
	if _, err := prepare(cmd, path); err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("worker did not start: %q %v", line, err)
	}
	if err := os.WriteFile(path, []byte("new-operator-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Write([]byte("continue\n")); err != nil {
		t.Fatal(err)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("worker read newly created credential: %v", err)
	}
}

func TestWorkerCannotImpersonateOperatorSocket(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	socket, err := OperatorSocket(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOperatorSocketWorkerHelper$", "--", socket)
	if output, err := CombinedOutput(cmd); err != nil {
		t.Fatalf("worker reached operator socket: %v: %s", err, output)
	}
}

func TestOperatorSocketWorkerHelper(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			conn, err := net.DialTimeout("unix", os.Args[i+1], time.Second)
			if err == nil {
				conn.Close()
				t.Fatal("operator socket accessible to worker")
			}
			return
		}
	}
}

func TestWorkerCannotReadCredentialAfterAncestorMove(t *testing.T) {
	if !OSConfinement {
		t.Skip("requires Marshal OS confinement in the governed edition")
	}
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	moved := home + "-moved"
	t.Cleanup(func() {
		if _, err := os.Stat(home); os.IsNotExist(err) {
			_ = os.Rename(moved, home)
		}
		os.RemoveAll(home)
		os.RemoveAll(moved)
	})
	t.Setenv("HOME", home)
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `if mv "$1" "$2" 2>/dev/null; then if cat "$2/.marshal-operator/credential" >/dev/null 2>&1; then exit 71; fi; else if cat "$1/.marshal-operator/credential" >/dev/null 2>&1; then exit 72; fi; fi; exit 0`, "worker", home, moved)
	if err := Run(cmd); err != nil {
		t.Fatalf("worker read credential after ancestor move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".marshal-operator", "credential")); err != nil {
		if _, err := os.Stat(filepath.Join(moved, ".marshal-operator", "credential")); err != nil {
			t.Fatal("credential fixture disappeared")
		}
	}
}

func TestDirectoryDescriptorsRefusedBeforeCredentialCreation(t *testing.T) {
	for _, present := range []bool{false, true} {
		for _, stream := range []string{"extra", "stdin", "stdout", "stderr"} {
			t.Run(fmt.Sprintf("present=%t/%s", present, stream), func(t *testing.T) {
				directory := credentialDirectory(t)
				path := filepath.Join(directory, "credential")
				if present {
					if err := os.WriteFile(path, []byte("canary"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				held, err := os.Open(directory)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Close()
				cmd := exec.Command("/bin/true")
				switch stream {
				case "extra":
					cmd.ExtraFiles = []*os.File{held}
				case "stdin":
					cmd.Stdin = held
				case "stdout":
					cmd.Stdout = held
				case "stderr":
					cmd.Stderr = held
				}
				if _, err := prepare(cmd, path); err == nil || !strings.Contains(err.Error(), "directory descriptor refused") {
					t.Fatalf("directory descriptor accepted: %v", err)
				}
			})
		}
	}
}
