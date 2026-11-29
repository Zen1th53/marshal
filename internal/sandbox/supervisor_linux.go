//go:build linux && (amd64 || arm64)

package sandbox

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"golang.org/x/sys/unix"
)

const supervisorArg = "__marshal_socket_supervisor"
const supervisorPath = "/run/marshal-supervisor"

type Refusal struct {
	Host      string
	Port      int
	Operation string
	// LocalKernelDiscovery marks only a denied NETLINK_ROUTE socket request.
	// It never grants a socket or suppresses the durable denial audit.
	LocalKernelDiscovery bool
}

// The trampoline runs on a locked thread and execs from that same thread:
// seccomp is inherited by the executable and every subsequent descendant.
func init() {
	if len(os.Args) > 3 && os.Args[1] == supervisorArg {
		runtime.LockOSThread()
		if err := enterSupervisor(os.Args[2], os.Args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(125)
		}
		os.Exit(125)
	}
}

func nativeAuditArch() uint32 {
	switch runtime.GOARCH {
	case "amd64":
		return unix.AUDIT_ARCH_X86_64
	case "arm64":
		return unix.AUDIT_ARCH_AARCH64
	}
	return 0
}

func socketFilter() []unix.SockFilter {
	var f []unix.SockFilter
	stmt := func(code uint16, k uint32) { f = append(f, unix.SockFilter{Code: code, K: k}) }
	jump := func(k uint32, yes, no uint8) {
		f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: k, Jt: yes, Jf: no})
	}
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 4)
	jump(nativeAuditArch(), 1, 0)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0)
	// The amd64 x32 ABI sets 0x40000000 in the syscall number. No native
	// syscall uses that bit on any supported arch, so it is trapped everywhere.
	f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1})
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	jump(unix.SYS_SOCKET, 0, 7)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 16)
	jump(unix.AF_INET, 0, 4)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 24)
	stmt(unix.BPF_ALU|unix.BPF_AND|unix.BPF_K, 15)
	jump(unix.SOCK_STREAM, 0, 1)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	jump(unix.SYS_SENDMSG, 0, 6)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 16)
	jump(3, 0, 3)
	stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 32)
	f = append(f, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: unix.MSG_FASTOPEN, Jt: 1})
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	for _, nr := range []int{unix.SYS_CONNECT, unix.SYS_SENDTO, unix.SYS_SENDMMSG, unix.SYS_IO_URING_SETUP, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_GETFD, unix.SYS_SETNS, unix.SYS_UNSHARE, unix.SYS_MOUNT, unix.SYS_OPEN_BY_HANDLE_AT} {
		jump(uint32(nr), 0, 1)
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_USER_NOTIF)
	}
	stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	return f
}

func enterSupervisor(socketPath string, argv []string) error {
	socket, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	if err := unix.Connect(socket, &unix.SockaddrUnix{Name: socketPath}); err != nil {
		return err
	}
	if socket != 3 {
		if err := unix.Dup3(socket, 3, unix.O_CLOEXEC); err != nil {
			return err
		}
		unix.Close(socket)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	f := socketFilter()
	prog := unix.SockFprog{Len: uint16(len(f)), Filter: &f[0]}
	fd, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&prog)))
	if errno != 0 {
		return fmt.Errorf("socket confinement unavailable: %w", errno)
	}
	if err := unix.Sendmsg(3, []byte{1}, unix.UnixRights(int(fd)), nil, 0); err != nil {
		return err
	}
	unix.Close(int(fd))
	unix.Close(3)
	if err := workerlaunch.RestrictSocketDestinations(); err != nil {
		return err
	}
	// No inherited supervisor descriptor or authority reaches worker code.
	return unix.Exec(argv[0], argv, os.Environ())
}

func SupervisedArgv(argv []string) ([]string, string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, "", err
	}
	return append([]string{supervisorPath, supervisorArg, "/run/marshal-observer.sock"}, argv...), exe, nil
}

// These structs are the fixed Linux seccomp notification ABI.
type notification struct {
	ID    uint64
	PID   uint32
	Flags uint32
	Nr    int32
	Arch  uint32
	IP    uint64
	Args  [6]uint64
}
type response struct {
	ID    uint64
	Val   int64
	Error int32
	Flags uint32
}

func ioctl(fd int, op uint, ptr unsafe.Pointer) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(op), uintptr(ptr))
	if e != 0 {
		return e
	}
	return nil
}

// AttachSupervisor must be called before Start. All errors terminate the
// governed process; no failed observer is allowed to leave a worker running.
func AttachSupervisor(ctx context.Context, cmd *exec.Cmd, socketPath string, observe func(context.Context, Refusal) error) (func() error, error) {
	if observe == nil {
		return nil, errors.New("socket refusal observer required")
	}
	connector, err := workerlaunch.NewSocketConnector()
	if err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		connector.Close()
		return nil, err
	}
	if err := os.Chmod(socketPath, 0600); err != nil {
		listener.Close()
		connector.Close()
		return nil, err
	}
	return func() error {
		defer listener.Close()
		defer connector.Close()
		var conn *net.UnixConn
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			listener.SetDeadline(time.Now().Add(100 * time.Millisecond))
			conn, err = listener.AcceptUnix()
			if err == nil {
				break
			}
			if e, ok := err.(net.Error); !ok || !e.Timeout() {
				return err
			}
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var data [1]byte
		control := make([]byte, unix.CmsgSpace(4))
		_, n, _, _, err := conn.ReadMsgUnix(data[:], control)
		if err != nil {
			return err
		}
		msgs, err := unix.ParseSocketControlMessage(control[:n])
		if err != nil || len(msgs) != 1 {
			return errors.New("missing seccomp observer")
		}
		rights, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(rights) != 1 {
			return errors.New("invalid seccomp observer")
		}
		fd := rights[0]
		defer unix.Close(fd)
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			if _, err := unix.Poll(p, 100); err != nil && err != unix.EINTR {
				return err
			}
			if p[0].Revents&unix.POLLIN == 0 {
				continue
			}
			var req notification
			if err := ioctl(fd, unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&req)); err != nil {
				if err == unix.EINTR || err == unix.ENOENT {
					continue
				}
				return err
			}
			refusal := Refusal{Host: "socket-operation", Operation: strconv.Itoa(int(req.Nr))}
			allow := connectedSend(req)
			if req.Arch == nativeAuditArch() && req.Nr == unix.SYS_CONNECT {
				var addr [128]byte
				size := req.Args[2]
				if size > uint64(len(addr)) {
					size = uint64(len(addr))
				}
				local := []unix.Iovec{{Base: &addr[0], Len: size}}
				remote := []unix.RemoteIovec{{Base: uintptr(req.Args[1]), Len: int(size)}}
				n, readErr := unix.ProcessVMReadv(int(req.PID), local, remote, 0)
				if readErr == nil && n >= 8 && binary.LittleEndian.Uint16(addr[:2]) == unix.AF_INET {
					refusal.Host = net.IP(addr[4:8]).String()
					refusal.Port = int(binary.BigEndian.Uint16(addr[2:4]))
					allow = refusal.Host == "127.0.0.1" && refusal.Port == 18080
				}
				// The worker's network namespace is private: Extreme also lets
				// it reach its own loopback (a dev server the task started) and
				// local Unix sockets. Community refuses them.
				if !allow && readErr == nil {
					allow = buildSupervisorAllowsConnect(addr[:n]) || connector.AllowsUnix(addr[:n])
				}
				if allow && readErr == nil && n == int(req.Args[2]) {
					connectErr := connector.Connect(int(req.PID), int(req.Args[0]), addr[:n], func() error { return ioctl(fd, unix.SECCOMP_IOCTL_NOTIF_ID_VALID, unsafe.Pointer(&req.ID)) })
					resp := response{ID: req.ID}
					if connectErr != nil {
						errno, ok := connectErr.(syscall.Errno)
						if !ok {
							errno = unix.EACCES
						}
						resp.Error = -int32(errno)
					}
					if err := ioctl(fd, unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&resp)); err != nil && err != unix.ENOENT {
						return err
					}
					continue
				}
				allow = false
			} else if req.Arch == nativeAuditArch() && req.Nr == unix.SYS_SENDTO && !allow && req.Args[4] != 0 {
				// A datagram (or Fast Open) send names its destination.
				var addr [128]byte
				size := req.Args[5]
				if size > uint64(len(addr)) {
					size = uint64(len(addr))
				}
				local := []unix.Iovec{{Base: &addr[0], Len: size}}
				remote := []unix.RemoteIovec{{Base: uintptr(req.Args[4]), Len: int(size)}}
				if n, readErr := unix.ProcessVMReadv(int(req.PID), local, remote, 0); readErr == nil {
					allow = buildSupervisorAllowsConnect(addr[:n])
				}
			} else if req.Arch == nativeAuditArch() && req.Nr == unix.SYS_SENDMSG && buildSupervisorAllowsMsgSend() {
				// Extreme only: Community never reads worker memory to allow a
				// sendmsg. The msghdr and the name it points to are read the
				// same way as a connect or sendto destination.
				pid := int(req.PID)
				if hdr, readErr := readWorkerMemory(pid, req.Args[1], msghdrNameSize); readErr == nil {
					allow = msgSendAllowed(hdr, req.Args[2], func(ptr, size uint64) []byte {
						addr, err := readWorkerMemory(pid, ptr, min(size, 128))
						if err != nil {
							return nil
						}
						return addr
					})
				}
			} else if req.Arch == nativeAuditArch() && req.Nr == unix.SYS_SOCKET {
				refusal.Host = fmt.Sprintf("socket-family-%d-type-%d", req.Args[0], req.Args[1]&15)
				refusal.LocalKernelDiscovery = deniedNetlinkDiscovery(req)
				allow = buildSupervisorAllowsSocket(req.Args[0])
			}
			resp := response{ID: req.ID, Error: -int32(unix.EACCES)}
			if allow {
				resp.Error = 0
				resp.Flags = unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE
			} else {
				if err := observe(ctx, refusal); err != nil {
					return fmt.Errorf("refusal delivery failed: %w", err)
				}
			}
			if err := ioctl(fd, unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&resp)); err != nil && err != unix.ENOENT {
				return err
			}
		}
	}, nil
}

// OpenCode/Bun probes local interfaces with NETLINK_ROUTE before doing useful
// work. The socket is still refused by seccomp. This marker distinguishes the
// denied local query from an actionable network egress attempt.
func deniedNetlinkDiscovery(req notification) bool {
	const permittedFlags = uint64(unix.SOCK_CLOEXEC | unix.SOCK_NONBLOCK)
	return req.Arch == nativeAuditArch() && req.Nr == unix.SYS_SOCKET &&
		req.Args[0] == unix.AF_NETLINK && req.Args[1]&^permittedFlags == unix.SOCK_RAW &&
		req.Args[2] == unix.NETLINK_ROUTE
}

// A destination-free send cannot open a connection. Workers inherit no socket
// descriptors and can create only TCP streams; connect confines those streams
// to the proxy. Explicit destinations and Fast Open still require refusal.
func connectedSend(req notification) bool {
	return req.Arch == nativeAuditArch() && req.Nr == unix.SYS_SENDTO && req.Args[4] == 0 && req.Args[3]&unix.MSG_FASTOPEN == 0
}

// msghdrNameSize covers msg_name (offset 0) and msg_namelen (offset 8) of the
// x86_64 struct msghdr; the rest of the header does not choose a destination.
const msghdrNameSize = 12

// msgSendAllowed decides an intercepted sendmsg from the worker's msghdr. With
// no msg_name and no Fast Open the send goes to the socket's existing peer,
// which connect already confined: inside the worker's private network
// namespace that peer is the proxy, its own loopback or an abstract socket. A
// named destination gets the same check as connect and sendto. Like those, the
// decision rests on worker memory read before the kernel acts, so it narrows
// nothing the namespace does not already enforce. Community refuses every
// sendmsg here without reading the destination.
func msgSendAllowed(hdr []byte, flags uint64, readName func(ptr, size uint64) []byte) bool {
	if !buildSupervisorAllowsMsgSend() || len(hdr) < msghdrNameSize {
		return false
	}
	name := binary.LittleEndian.Uint64(hdr[0:8])
	if name == 0 {
		return flags&unix.MSG_FASTOPEN == 0
	}
	return buildSupervisorAllowsConnect(readName(name, uint64(binary.LittleEndian.Uint32(hdr[8:12]))))
}

// readWorkerMemory copies up to size bytes at ptr out of the worker; a short
// read returns only the bytes the kernel copied.
func readWorkerMemory(pid int, ptr, size uint64) ([]byte, error) {
	buf := make([]byte, size)
	if size == 0 {
		return buf, nil
	}
	local := []unix.Iovec{{Base: &buf[0], Len: size}}
	remote := []unix.RemoteIovec{{Base: uintptr(ptr), Len: int(size)}}
	n, err := unix.ProcessVMReadv(pid, local, remote, 0)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}
