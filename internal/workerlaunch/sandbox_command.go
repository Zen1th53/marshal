package workerlaunch

import (
	"os"
	"path/filepath"
)

const sandboxWorkerExecutable = "/run/marshal-worker-launch"

// SandboxSocketBoundary places the notification supervisor after a trusted
// filesystem sandbox bootstrap. It mounts only the executable and exact worker
// protocol endpoints; it never grants a terminal or operator socket to workers.
func SandboxSocketBoundary(command []string) ([]string, []string, error) {
	grants := allowedWorkerSockets()
	argv, err := supervisedWorkerArgs(command, grants)
	if err != nil {
		return nil, nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	mounts := []string{"--ro-bind", executable, sandboxWorkerExecutable}
	for _, path := range grants {
		mounts = append(mounts, "--ro-bind", path, path)
	}
	argv[0] = sandboxWorkerExecutable
	return mounts, argv, nil
}

// socketSandboxCommand recognizes only the actual final command of a
// host-generated bubblewrap envelope. Marker words inside environment values
// or the provider's arguments cannot turn an arbitrary command into a bootstrap.
func socketSandboxCommand(command []string) bool {
	if len(command) == 0 {
		return false
	}
	binary, err := bubblewrapBinary()
	if err != nil {
		return false
	}
	canonical, err := filepath.EvalSymlinks(command[0])
	if err != nil {
		return false
	}
	trusted, err := filepath.EvalSymlinks(binary)
	if err != nil || canonical != trusted {
		return false
	}
	one := map[string]bool{"--proc": true, "--dev": true, "--tmpfs": true, "--dir": true, "--chdir": true, "--unsetenv": true, "--size": true, "--perms": true, "--hostname": true, "--uid": true, "--gid": true, "--cap-add": true, "--cap-drop": true}
	two := map[string]bool{"--bind": true, "--ro-bind": true, "--dev-bind": true, "--setenv": true, "--symlink": true, "--chmod": true}
	zero := map[string]bool{"--die-with-parent": true, "--new-session": true, "--unshare-user": true, "--unshare-pid": true, "--unshare-net": true, "--unshare-ipc": true, "--unshare-uts": true, "--unshare-cgroup": true, "--clearenv": true}
	for i := 1; i < len(command); {
		option := command[i]
		if option == "--" {
			return i+2 < len(command) && command[i+1] == sandboxWorkerExecutable && command[i+2] == "__marshal_worker_socket_supervisor"
		}
		switch {
		case one[option]:
			i += 2
		case two[option]:
			i += 3
		case zero[option]:
			i++
		default:
			return false
		}
	}
	return false
}
