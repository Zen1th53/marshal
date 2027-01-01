//go:build external

package process

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsProcess(t *testing.T) {
	switch os.Getenv("MARSHAL_TEST_CHILD") {
	case "child":
		time.Sleep(time.Minute)
		return
	case "parent":
		c := exec.Command(os.Args[0], "-test.run=^TestWindowsProcess$")
		c.Env = append(os.Environ(), "MARSHAL_TEST_CHILD=child")
		c.Stdout = os.Stdout
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Println("ready")
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "say hello.cmd")
	if err := os.WriteFile(script, []byte("@echo %~1\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Start(Order{Program: script, Args: []string{"two words"}, Folder: dir, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(p.Output())
	p.Output().Close()
	if err != nil || strings.TrimSpace(string(data)) != "two words" || p.Stop() != nil {
		t.Fatal(string(data), err)
	}
	p, err = Start(Order{Program: os.Args[0], Args: []string{"-test.run=^TestWindowsProcess$"}, Env: append(os.Environ(), "MARSHAL_TEST_CHILD=parent")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.StopNow()
	defer p.Output().Close()
	in := bufio.NewReader(p.Output())
	if line, err := in.ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatal(line, err)
	}
	then := time.Now()
	if err := p.Stop(); err != nil || time.Since(then) < 3*time.Second {
		t.Fatal(err, time.Since(then))
	}
	if _, err := io.Copy(io.Discard, in); err != nil {
		t.Fatal(err)
	}
}
