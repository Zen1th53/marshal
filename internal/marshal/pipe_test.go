package marshal

import (
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDesktopStop(t *testing.T) {
	modes := []string{"stop\n", "ignored\r\nstop\r\n"}
	if runtime.GOOS == "windows" {
		modes = append(modes, "")
	}
	for _, line := range modes {
		t.Run(line, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv(stateVariable, t.TempDir())
			t.Setenv("MARSHAL_WEB_OPEN", "0")
			t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
			t.Setenv("MARSHAL_WEB_ADDR", "")
			t.Setenv("PATH", t.TempDir())
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			defer write.Close()
			old := os.Stdin
			os.Stdin = read
			defer func() { os.Stdin = old }()
			output, send := io.Pipe()
			defer output.Close()
			done := make(chan int, 1)
			go func() { code := Run(nil, send, io.Discard); send.Close(); done <- code }()
			buf := make([]byte, 4096)
			n, err := output.Read(buf)
			if err != nil || !strings.HasPrefix(string(buf[:n]), "Marshal is open at http://127.0.0.1:") {
				t.Fatal("no link", err)
			}
			if line == "" {
				write.Close()
			} else if _, err = write.WriteString(line); err != nil {
				t.Fatal(err)
			}
			select {
			case code := <-done:
				if code != 0 {
					t.Fatal(code)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still running")
			}
		})
	}
}
