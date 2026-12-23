//go:build linux && (amd64 || arm64)

package workerlaunch

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const workerSupervisorArg = "__marshal_worker_socket_supervisor"
const workerFilterArg = "__marshal_worker_socket_filter"

type workerNotification struct {
	ID    uint64
	PID   uint32
	Flags uint32
	Nr    int32
	Arch  uint32
	IP    uint64
	Args  [6]uint64
}
type workerResponse struct {
	ID    uint64
	Val   int64
	Error int32
	Flags uint32
}

func init() {
	if len(os.Args) < 3 {
		return
	}
	var err error
	switch os.Args[1] {
	case workerSupervisorArg:
		err = runWorkerSupervisor(os.Args[2:])
	case workerFilterArg:
		runtime.LockOSThread()
		err = enterWorkerFilter(os.Args[2:])
	default:
		return
	}
	fmt.Fprintln(os.Stderr, "worker socket confinement:", err)
	os.Exit(125)
}

func workerAuditArch() uint32 {
	if runtime.GOARCH == "arm64" {
		return unix.AUDIT_ARCH_AARCH64
	}
	return unix.AUDIT_ARCH_X86_64
}

// Addresses are never approved with CONTINUE. The supervisor copies the
// address and operates on a duplicate of the actual socket description.
func workerSocketFilter() []unix.SockFilter {
	var f []unix.SockFilter
	stmt := func(code uint16, k uint32) { f = append(f, unix.SockFilter{Code: code, K: k}) }
	jump := func(k uint32, yes, no uint8) {
		f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: k, Jt: yes, Jf: no})
	}
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 4)
	jump(workerAuditArch(), 1, 0)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EACCES))
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0)
	f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1})
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EACCES))
	jump(unix.SYS_CONNECT, 0, 1)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	// A destination-free sendto cannot choose a new peer. All other destination
	// APIs are refused, including io_uring and ancillary descriptor delivery.
	// A sendto with a destination is emulated: only the kernel over netlink.
	jump(unix.SYS_SENDTO, 0, 5)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 48)
	jump(0, 0, 2)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 52)
	jump(0, 1, 0)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0)
	// sendmsg and sendmmsg are emulated: only destination-free sends without
	// ancillary data are performed, from copied bytes (resolvers need them).
	jump(unix.SYS_SENDMSG, 0, 1)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	jump(unix.SYS_SENDMMSG, 0, 1)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	for _, nr := range []int{unix.SYS_IO_URING_SETUP, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_GETFD, unix.SYS_SETNS, unix.SYS_UNSHARE, unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_OPEN_TREE, unix.SYS_MOVE_MOUNT, unix.SYS_FSOPEN, unix.SYS_FSMOUNT, unix.SYS_MOUNT_SETATTR, unix.SYS_OPEN_BY_HANDLE_AT} {
		jump(uint32(nr), 0, 1)
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EACCES))
	}
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	return f
}

func enterWorkerFilter(argv []string) error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	f := workerSocketFilter()
	prog := unix.SockFprog{Len: uint16(len(f)), Filter: &f[0]}
	fd, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&prog)))
	if errno != 0 {
		return errno
	}
	// sendmsg is denied by the installed filter. Hand off the listener using the
	// preexisting stream's ordinary write: the parent obtains it through pidfd.
	if _, err := unix.Write(4, []byte(strconv.Itoa(int(fd))+"\n")); err != nil {
		return err
	}
	var ack [1]byte
	if n, err := unix.Read(4, ack[:]); err != nil || n != 1 || ack[0] != 1 {
		return fmt.Errorf("socket supervisor handshake incomplete: %v", err)
	}
	unix.Close(4)
	unix.Close(int(fd))
	return unix.Exec(argv[0], argv, os.Environ())
}

func workerIoctl(fd int, op uint, p unsafe.Pointer) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(op), uintptr(p))
	if errno != 0 {
		return errno
	}
	return nil
}

func runWorkerSupervisor(args []string) error {
	count, err := strconv.Atoi(args[0])
	if err != nil || count < 0 || len(args) < count*3+2 {
		return fmt.Errorf("invalid supervisor arguments")
	}
	// Pin the original endpoint inodes. A worker cannot redirect a granted path
	// to another owner's socket by renaming directories or replacing a symlink.
	grants := map[string]int{}
	for i := 0; i < count; i++ {
		path := args[1+i*3]
		expectedDev, devErr := strconv.ParseUint(args[2+i*3], 10, 64)
		expectedIno, inoErr := strconv.ParseUint(args[3+i*3], 10, 64)
		if devErr != nil || inoErr != nil {
			return fmt.Errorf("invalid endpoint identity")
		}
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		if uint64(st.Dev) != expectedDev || st.Ino != expectedIno {
			return fmt.Errorf("worker endpoint changed since registration")
		}
		if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
			return fmt.Errorf("worker grant is not a socket")
		}
		grants[path] = fd
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	if err := unix.SetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_PASSCRED, 1); err != nil {
		return err
	}
	parent := os.NewFile(uintptr(pair[0]), "supervisor-parent")
	defer parent.Close()
	child := os.NewFile(uintptr(pair[1]), "supervisor-child")
	defer child.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	argv := args[count*3+1:]
	cmd := exec.Command(exe, append([]string{workerFilterArg}, argv...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	null, err := os.Open("/dev/null")
	if err != nil {
		return err
	}
	defer null.Close()
	cmd.ExtraFiles = []*os.File{null, child}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer cmd.Process.Kill()
	child.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	controlFD := pair[0]
	var buf [32]byte
	control := make([]byte, unix.CmsgSpace(unix.SizeofUcred))
	n, controlN, _, _, err := unix.Recvmsg(controlFD, buf[:], control, 0)
	if err != nil {
		return err
	}
	messages, err := unix.ParseSocketControlMessage(control[:controlN])
	if err != nil || len(messages) != 1 {
		return fmt.Errorf("missing worker credentials")
	}
	credentials, err := unix.ParseUnixCredentials(&messages[0])
	if err != nil {
		return err
	}
	// Kernel credentials identify the notifying descendant across nested PID
	// namespaces. Never trust a PID supplied in the worker's message body.
	pidfd, err := unix.PidfdOpen(int(credentials.Pid), 0)
	if err != nil {
		return err
	}
	defer unix.Close(pidfd)
	listenerNumber, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		return err
	}
	listener, err := unix.PidfdGetfd(pidfd, listenerNumber, 0)
	if err != nil {
		return fmt.Errorf("duplicate notification listener: %w", err)
	}
	defer unix.Close(listener)
	// Only the direct parent can inspect workers. The supervisor itself must
	// never expose its memory or pinned grant descriptors through proc.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return err
	}
	if _, err := unix.Write(controlFD, []byte{1}); err != nil {
		return err
	}
	for {
		select {
		case err := <-done:
			if err == nil {
				os.Exit(0)
			}
			if exit, ok := err.(*exec.ExitError); ok {
				os.Exit(exitCode(exit.ProcessState))
			}
			return err
		default:
		}
		poll := []unix.PollFd{{Fd: int32(listener), Events: unix.POLLIN}}
		if _, err := unix.Poll(poll, 50); err != nil && err != unix.EINTR {
			return err
		}
		if poll[0].Revents&unix.POLLIN == 0 {
			continue
		}
		var req workerNotification
		if err := workerIoctl(listener, unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&req)); err != nil {
			if err == unix.ENOENT || err == unix.EINTR {
				continue
			}
			return err
		}
		valid := func() error { return workerIoctl(listener, unix.SECCOMP_IOCTL_NOTIF_ID_VALID, unsafe.Pointer(&req.ID)) }
		var result error
		var value int64
		switch req.Nr {
		case unix.SYS_SENDMSG, unix.SYS_SENDMMSG, unix.SYS_SENDTO:
			value, result = emulateWorkerSend(req, valid)
		default:
			result = emulateWorkerConnect(req, grants, valid)
		}
		resp := workerResponse{ID: req.ID, Val: value}
		if result != nil {
			resp.Val = 0
			errno, ok := result.(syscall.Errno)
			if !ok {
				errno = unix.EACCES
			}
			resp.Error = -int32(errno)
		}
		if err := workerIoctl(listener, unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&resp)); err != nil && err != unix.ENOENT {
			return err
		}
	}
}

// exitCode passes the end of the worker on. A signal is reported as 128 and its
// number, because the reader of this process sees only an exit code; without
// that, a killed worker would look like one that failed by itself.
func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}

func emulateWorkerConnect(req workerNotification, grants map[string]int, valid func() error) error {
	if req.Arch != workerAuditArch() || req.Nr != unix.SYS_CONNECT || req.Args[2] < 2 || req.Args[2] > 128 {
		return unix.EACCES
	}
	var addr [128]byte
	size := req.Args[2]
	local := []unix.Iovec{{Base: &addr[0], Len: size}}
	remote := []unix.RemoteIovec{{Base: uintptr(req.Args[1]), Len: int(size)}}
	n, err := unix.ProcessVMReadv(int(req.PID), local, remote, 0)
	if err != nil || n != int(size) {
		return unix.EACCES
	}
	connector := &SocketConnector{grants: grants}
	if binary.NativeEndian.Uint16(addr[:2]) == unix.AF_UNIX && !connector.AllowsUnix(addr[:n]) {
		return unix.EACCES
	}
	return connector.Connect(int(req.PID), int(req.Args[0]), addr[:n], valid)
}

// SocketConnector pins trusted worker protocol endpoints for one launch. It
// never resumes an address-bearing syscall on mutable worker memory.
type SocketConnector struct{ grants map[string]int }

func NewSocketConnector() (*SocketConnector, error) {
	c := &SocketConnector{grants: map[string]int{}}
	workerSockets.Lock()
	defer workerSockets.Unlock()
	for path, info := range workerSockets.identities {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			c.Close()
			return nil, err
		}
		var st unix.Stat_t
		original, ok := info.Sys().(*syscall.Stat_t)
		if err := unix.Fstat(fd, &st); err != nil || !ok || st.Dev != uint64(original.Dev) || st.Ino != original.Ino {
			unix.Close(fd)
			c.Close()
			return nil, fmt.Errorf("worker endpoint changed since registration")
		}
		c.grants[path] = fd
	}
	return c, nil
}
func (c *SocketConnector) Close() {
	for _, fd := range c.grants {
		unix.Close(fd)
	}
}
func unixAddressPath(addr []byte) string {
	if len(addr) < 3 || binary.NativeEndian.Uint16(addr[:2]) != unix.AF_UNIX || addr[2] == 0 {
		return ""
	}
	path := string(addr[2:])
	if i := strings.IndexByte(path, 0); i >= 0 {
		path = path[:i]
	}
	return path
}
func (c *SocketConnector) AllowsUnix(addr []byte) bool {
	_, ok := c.grants[unixAddressPath(addr)]
	return ok
}
func (c *SocketConnector) Connect(pid, descriptor int, address []byte, valid func() error) error {
	if len(address) < 2 || len(address) > 128 {
		return unix.EACCES
	}
	addr := append([]byte(nil), address...)
	if binary.NativeEndian.Uint16(addr[:2]) == unix.AF_UNIX && len(addr) > 2 && addr[2] != 0 {
		pinned, ok := c.grants[unixAddressPath(addr)]
		if !ok {
			return unix.EACCES
		}
		path := "/proc/self/fd/" + strconv.Itoa(pinned)
		addr = make([]byte, 2+len(path)+1)
		binary.NativeEndian.PutUint16(addr[:2], unix.AF_UNIX)
		copy(addr[2:], path)
	}
	pidfd, err := openWorkerPidfd(pid)
	if err != nil {
		return unix.EACCES
	}
	defer unix.Close(pidfd)
	fd, err := unix.PidfdGetfd(pidfd, descriptor, 0)
	if err != nil {
		return unix.EACCES
	}
	defer unix.Close(fd)
	// Validate after acquiring the stable descriptor: PID reuse after a cancelled
	// notification must never turn an owner process into the syscall target.
	if valid == nil || valid() != nil {
		return unix.EACCES
	}
	// Bound blocking connects so one worker cannot stall every descendant's
	// notification indefinitely. Nonblocking callers keep their original result.
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		return err
	}
	if flags&unix.O_NONBLOCK == 0 {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags|unix.O_NONBLOCK); err != nil {
			return err
		}
		defer unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags)
	}
	_, _, errno := unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&addr[0])), uintptr(len(addr)))
	if errno == unix.EINPROGRESS && flags&unix.O_NONBLOCK == 0 {
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		if _, err := unix.Poll(poll, 5000); err != nil {
			return err
		}
		if poll[0].Revents == 0 {
			return unix.ETIMEDOUT
		}
		pending, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if err != nil {
			return err
		}
		errno = syscall.Errno(pending)
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func openWorkerPidfd(pid int) (int, error) {
	// PIDFD_THREAD is defined by Linux as O_EXCL; older kernels reject it.
	fd, err := unix.PidfdOpen(pid, unix.O_EXCL)
	if err == nil {
		return fd, nil
	}
	// Older kernels accept only the thread group leader. Threads share the
	// socket table in supported provider runtimes; an unavailable descriptor
	// fails closed rather than continuing the original syscall.
	data, readErr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if readErr != nil {
		return -1, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Tgid:") {
			leader, e := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Tgid:")))
			if e != nil {
				return -1, e
			}
			return unix.PidfdOpen(leader, 0)
		}
	}
	return -1, err
}

// RestrictSocketDestinations adds a listener-free filter after the trusted
// observer handoff. This closes the bootstrap sendmsg exception and named
// send races while leaving connect to the existing notification listener.
func RestrictSocketDestinations() error {
	f := workerSocketFilter()
	for i := range f {
		if f[i].Code == unix.BPF_RET|unix.BPF_K && f[i].K == unix.SECCOMP_RET_USER_NOTIF {
			f[i].K = unix.SECCOMP_RET_ALLOW
		}
	}
	prog := unix.SockFprog{Len: uint16(len(f)), Filter: &f[0]}
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&prog)))
	if errno != 0 {
		return errno
	}
	return nil
}

func supervisedWorkerArgs(args []string, grants []string) ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	out := []string{exe, workerSupervisorArg, strconv.Itoa(len(grants))}
	workerSockets.Lock()
	defer workerSockets.Unlock()
	for _, path := range grants {
		info := workerSockets.identities[path]
		if info == nil {
			return nil, fmt.Errorf("worker endpoint revoked")
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil, fmt.Errorf("worker endpoint identity unavailable")
		}
		out = append(out, path, strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(st.Ino, 10))
	}

	return append(out, args...), nil
}

const (
	workerMsghdrSize   = 56
	workerMmsghdrSize  = 64
	workerMaxIovecs    = 1024
	workerMaxSendBytes = 1 << 20
)

func readWorkerMemory(pid int, address uint64, size int) ([]byte, error) {
	buf := make([]byte, size)
	if size == 0 {
		return buf, nil
	}
	local := []unix.Iovec{{Base: &buf[0]}}
	local[0].SetLen(size)
	remote := []unix.RemoteIovec{{Base: uintptr(address), Len: size}}
	n, err := unix.ProcessVMReadv(pid, local, remote, 0)
	if err != nil || n != size {
		return nil, unix.EFAULT
	}
	return buf, nil
}

// workerKernelNetlink accepts only a netlink address of the kernel (port 0).
func workerKernelNetlink(pid int, name, size uint64) (unix.Sockaddr, error) {
	if size < unix.SizeofSockaddrNetlink || size > 128 {
		return nil, unix.EACCES
	}
	addr, err := readWorkerMemory(pid, name, unix.SizeofSockaddrNetlink)
	if err != nil {
		return nil, err
	}
	if binary.NativeEndian.Uint16(addr[0:2]) != unix.AF_NETLINK || binary.NativeEndian.Uint32(addr[4:8]) != 0 {
		return nil, unix.EACCES
	}
	return &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: binary.NativeEndian.Uint32(addr[8:12])}, nil
}

// workerSendPayload copies one msghdr's bytes. Ancillary data is refused. The
// only destination allowed is the kernel over netlink (nested sandboxes set up
// their own loopback); every other send must go to the peer that connect
// already confined.
func workerSendPayload(pid int, header uint64) ([]byte, unix.Sockaddr, error) {
	hdr, err := readWorkerMemory(pid, header, workerMsghdrSize)
	if err != nil {
		return nil, nil, err
	}
	if binary.NativeEndian.Uint64(hdr[40:48]) != 0 {
		return nil, nil, unix.EACCES
	}
	var to unix.Sockaddr
	if name := binary.NativeEndian.Uint64(hdr[0:8]); name != 0 {
		if to, err = workerKernelNetlink(pid, name, uint64(binary.NativeEndian.Uint32(hdr[8:12]))); err != nil {
			return nil, nil, err
		}
	}
	count := binary.NativeEndian.Uint64(hdr[24:32])
	if count > workerMaxIovecs {
		return nil, nil, unix.EMSGSIZE
	}
	vectors, err := readWorkerMemory(pid, binary.NativeEndian.Uint64(hdr[16:24]), int(count)*16)
	if err != nil {
		return nil, nil, err
	}
	var payload []byte
	for i := 0; i < int(count); i++ {
		base := binary.NativeEndian.Uint64(vectors[i*16:])
		size := binary.NativeEndian.Uint64(vectors[i*16+8:])
		if size > workerMaxSendBytes || uint64(len(payload))+size > workerMaxSendBytes {
			return nil, nil, unix.EMSGSIZE
		}
		part, err := readWorkerMemory(pid, base, int(size))
		if err != nil {
			return nil, nil, err
		}
		payload = append(payload, part...)
	}
	return payload, to, nil
}

// emulateWorkerSend performs a destination-free sendmsg or sendmmsg on a
// duplicate of the worker's socket from bytes the supervisor copied first, so
// later changes to worker memory cannot choose a destination.
func emulateWorkerSend(req workerNotification, valid func() error) (int64, error) {
	if req.Arch != workerAuditArch() {
		return 0, unix.EACCES
	}
	pid := int(req.PID)
	flags := int(req.Args[2])
	if req.Nr == unix.SYS_SENDTO {
		flags = int(req.Args[3])
	}
	vectors := uint64(1)
	if req.Nr == unix.SYS_SENDMMSG {
		flags = int(req.Args[3])
		vectors = req.Args[2]
		if vectors > workerMaxIovecs {
			vectors = workerMaxIovecs
		}
	}
	if flags&unix.MSG_FASTOPEN != 0 {
		return 0, unix.EACCES
	}
	pidfd, err := openWorkerPidfd(pid)
	if err != nil {
		return 0, unix.EACCES
	}
	defer unix.Close(pidfd)
	fd, err := unix.PidfdGetfd(pidfd, int(req.Args[0]), 0)
	if err != nil {
		return 0, unix.EBADF
	}
	defer unix.Close(fd)
	if valid == nil || valid() != nil {
		return 0, unix.EACCES
	}
	blocking := false
	if fileFlags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err == nil {
		blocking = fileFlags&unix.O_NONBLOCK == 0 && flags&unix.MSG_DONTWAIT == 0
	}
	send := func(payload []byte, to unix.Sockaddr) (int, error) {
		if to != nil {
			if domain, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_DOMAIN); err != nil || domain != unix.AF_NETLINK {
				return 0, unix.EACCES
			}
		}
		for {
			n, err := unix.SendmsgN(fd, payload, nil, to, flags|unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL)
			if err != unix.EAGAIN || !blocking {
				return n, err
			}
			poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
			if ready, err := unix.Poll(poll, 5000); err != nil && err != unix.EINTR {
				return 0, err
			} else if ready == 0 {
				return 0, unix.EAGAIN
			}
		}
	}
	if req.Nr == unix.SYS_SENDTO {
		if req.Args[2] > workerMaxSendBytes {
			return 0, unix.EMSGSIZE
		}
		to, err := workerKernelNetlink(pid, req.Args[4], req.Args[5])
		if err != nil {
			return 0, err
		}
		payload, err := readWorkerMemory(pid, req.Args[1], int(req.Args[2]))
		if err != nil {
			return 0, err
		}
		n, err := send(payload, to)
		return int64(n), err
	}
	if req.Nr == unix.SYS_SENDMSG {
		payload, to, err := workerSendPayload(pid, req.Args[1])
		if err != nil {
			return 0, err
		}
		n, err := send(payload, to)
		return int64(n), err
	}
	sent := int64(0)
	for i := uint64(0); i < vectors; i++ {
		header := req.Args[1] + i*workerMmsghdrSize
		payload, to, err := workerSendPayload(pid, header)
		if err == nil {
			var n int
			n, err = send(payload, to)
			if err == nil {
				var length [4]byte
				binary.NativeEndian.PutUint32(length[:], uint32(n))
				local := []unix.Iovec{{Base: &length[0]}}
				local[0].SetLen(4)
				remote := []unix.RemoteIovec{{Base: uintptr(header + workerMsghdrSize), Len: 4}}
				if written, werr := unix.ProcessVMWritev(pid, local, remote, 0); werr != nil || written != 4 {
					err = unix.EFAULT
				}
			}
		}
		if err != nil {
			if sent == 0 {
				return 0, err
			}
			break
		}
		sent++
	}
	return sent, nil
}
