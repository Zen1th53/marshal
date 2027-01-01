package process

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The last handle to a job closes even when Marshal crashes. Windows then
// ends all members, so no list of old process numbers needs to be replayed.
func EndLeft(string) int { return 0 }

type Process struct {
	input         io.WriteCloser
	output        *os.File
	ended         chan struct{}
	interrupt     chan struct{}
	stop          sync.Once
	exit, stopErr error
}

func command(o Order) (*exec.Cmd, error) {
	cmd := exec.Command(o.Program, o.Args...)
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	attr := &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED}
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".cmd", ".bat":
		// cmd.exe has a different quoting convention from native executables.
		// The outer pair belongs to /s. Never let an argument end its quotes.
		words := append([]string{cmd.Path}, o.Args...)
		for i, word := range words {
			if strings.ContainsAny(word, "\"%\r\n") {
				return nil, os.ErrInvalid
			}
			words[i] = `"` + word + `"`
		}
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return nil, err
		}
		cmd = exec.Command(filepath.Join(system, "cmd.exe"))
		attr.CmdLine = `cmd.exe /d /v:off /s /c "` + strings.Join(words, " ") + `"`
	}
	cmd.Dir, cmd.Env = o.Folder, append([]string{}, o.Env...)
	cmd.SysProcAttr = attr
	return cmd, nil
}

func Start(o Order) (*Process, error) {
	cmd, err := command(o)
	if err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	p := &Process{ended: make(chan struct{}), interrupt: make(chan struct{})}
	if err = p.launch(cmd, job, o.Errors); err != nil {
		windows.CloseHandle(job)
		if p.input != nil {
			p.input.Close()
		}
		if p.output != nil {
			p.output.Close()
		}
		return nil, err
	}
	go p.watch(cmd, job)
	return p, nil
}

func (p *Process) launch(cmd *exec.Cmd, job windows.Handle, stderr bool) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	var err error
	p.input, err = cmd.StdinPipe()
	if err != nil {
		return err
	}
	var out *os.File
	p.output, out, err = os.Pipe()
	if err != nil {
		return err
	}
	defer out.Close()
	cmd.Stdout = out
	if stderr {
		cmd.Stderr = out
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	if err = admit(job, uint32(cmd.Process.Pid)); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return err
	}
	return nil
}

// The suspended child cannot start a grandchild before it joins the job.
// os/exec closes the initial thread handle, so reopen that single thread.
func admit(job windows.Handle, pid uint32) error {
	child, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(child)
	if err = windows.AssignProcessToJobObject(job, child); err != nil {
		return err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(thread)
		_, err = windows.ResumeThread(thread)
		return err
	}
	return err
}

// quiet waits for all job members, including children in other process groups.
func quiet(job windows.Handle, wait time.Duration) bool {
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION from the Windows API.
	var info struct {
		times                             [4]int64
		faults, total, active, terminated uint32
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(pollEvery) {
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
		if err == nil && info.active == 0 {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
}

func (p *Process) watch(cmd *exec.Cmd, job windows.Handle) {
	defer close(p.ended)
	defer windows.CloseHandle(job)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case p.exit = <-exited:
		exited = nil
	case <-p.interrupt:
	}
	if !quiet(job, 0) {
		// A detached app may have no console. Still give the children time.
		windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
		if !quiet(job, insist) {
			windows.TerminateJobObject(job, 1)
			if !quiet(job, force) {
				p.stopErr = errors.New("a program of the engine did not end")
				return
			}
		}
	}
	if exited != nil {
		p.exit = <-exited
	}
}

func (p *Process) clear() error {
	p.stop.Do(func() { close(p.interrupt) })
	<-p.ended
	return p.stopErr
}

func (p *Process) finish(grace time.Duration) error {
	p.input.Close()
	if grace > 0 {
		select {
		case <-p.ended:
			return p.stopErr
		case <-time.After(grace):
		}
	}
	return p.clear()
}
