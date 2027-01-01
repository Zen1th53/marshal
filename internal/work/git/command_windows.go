package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func gitCommand(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	if cmd.Err != nil {
		return cmd
	}
	attr := &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".cmd", ".bat":
		// cmd.exe has a different quoting convention from native executables.
		// The outer pair belongs to /s. Never let an argument end its quotes.
		words := append([]string{cmd.Path}, args...)
		for i, word := range words {
			if strings.ContainsAny(word, "\"%\r\n") {
				cmd.Err = os.ErrInvalid
				return cmd
			}
			words[i] = `"` + word + `"`
		}
		system, err := windows.GetSystemDirectory()
		if err != nil {
			cmd.Err = err
			return cmd
		}
		cmd = exec.CommandContext(ctx, filepath.Join(system, "cmd.exe"))
		attr.CmdLine = `cmd.exe /d /v:off /s /c "` + strings.Join(words, " ") + `"`
	}

	cmd.SysProcAttr = attr
	cmd.Cancel = func() error {
		return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
	}
	return cmd
}
