package workerlog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The tests below use this test binary as a fake worker and as the process
// that reads it, so that memory and crashes are those of a real process.
const (
	helperEnv = "MARSHAL_TEST_WORKERLOG_HELPER"
	// loadEnv sets the output of the load test in MiB.
	loadEnv = "MARSHAL_TEST_WORKERLOG_MIB"

	finalRecord = `{"type":"result","result":"ok"}`
)

func TestMain(m *testing.M) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		os.Exit(m.Run())
	}
	if err := helper(mode, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func helperCommand(mode string, args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), helperEnv+"="+mode)
	cmd.Stderr = os.Stderr
	return cmd
}

func helper(mode string, args []string) error {
	switch mode {
	case "worker":
		size, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		return fakeWorker(os.Stdout, size)
	case "host-alone", "host-stalled":
		report, err := fakeHost(args[0], args[1], mode == "host-stalled")
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	case "crash-before-result", "crash-after-result":
		a, err := Create(args[0], DefaultLimits())
		if err != nil {
			return err
		}
		if err := fakeWorker(a.Stdout(), 12<<20); err != nil {
			return err
		}
		if mode == "crash-after-result" {
			if err := a.Finish(5); err != nil {
				return err
			}
		}
		fmt.Println("ready")
		select {} // until it is killed
	}
	return fmt.Errorf("unknown helper %q", mode)
}

func fakeWorker(out io.Writer, size int) error {
	w := bufio.NewWriterSize(out, 64<<10)
	pad := strings.Repeat("x", 990)
	for n, i := 0, 0; n < size; i++ {
		k, err := fmt.Fprintf(w, "{\"type\":\"delta\",\"n\":%d,\"text\":\"%s\"}\n", i, pad)
		if err != nil {
			return err
		}
		n += k
	}
	fmt.Fprintln(w, finalRecord)
	return w.Flush()
}

type loadReport struct {
	Lines              int64
	Took               time.Duration
	PeakMiB            int64
	Delivered, Skipped int64
	// Sent counts the bytes the stalled client took before the worker ended.
	Sent int64
	Last string
}

// fakeHost reads a worker, records it and, when stalled is set, forwards it to
// a client that is connected and does not read until the worker has ended.
func fakeHost(dir, size string, stalled bool) (report loadReport, err error) {
	a, err := Create(dir, DefaultLimits())
	if err != nil {
		return report, err
	}
	var views Viewers
	lines := &lineCounter{}
	worker := helperCommand("worker", size)
	worker.Stdout = io.MultiWriter(a.Stdout(), &views, lines)

	received := make(chan []byte, 1)
	pumped := make(chan error, 1)
	readNow := make(chan struct{})
	if stalled {
		host, client, err := socketPair()
		if err != nil {
			return report, err
		}
		view := views.Attach(0)
		go func() {
			defer host.Close()
			for {
				batch, err := view.Next(context.Background())
				if err == io.EOF {
					pumped <- nil
					return
				}
				report.Skipped += batch.Skipped
				if _, err := host.Write(batch.Lines); err != nil {
					pumped <- err
					return
				}
				select {
				case <-readNow:
				default:
					report.Sent += int64(len(batch.Lines))
				}
			}
		}()
		go func() {
			<-readNow
			data, _ := io.ReadAll(client)
			received <- data
		}()
	}

	start := time.Now()
	if err := worker.Run(); err != nil {
		return report, err
	}
	report.Took = time.Since(start)
	views.Close()
	if err := a.Finish(worker.ProcessState.ExitCode()); err != nil {
		return report, err
	}
	if report.PeakMiB, err = peakMiB(); err != nil {
		return report, err
	}
	report.Lines = lines.n
	if stalled {
		close(readNow)
		data := <-received
		if err := <-pumped; err != nil {
			return report, err
		}
		report.Delivered = int64(bytes.Count(data, []byte{'\n'}))
		all := bytes.Split(bytes.TrimSuffix(data, []byte{'\n'}), []byte{'\n'})
		report.Last = string(all[len(all)-1])
	}
	return report, nil
}

type lineCounter struct{ n int64 }

func (c *lineCounter) Write(p []byte) (int, error) {
	c.n += int64(bytes.Count(p, []byte{'\n'}))
	return len(p), nil
}

func socketPair() (host, client net.Conn, err error) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, err
	}
	conns := [2]net.Conn{}
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "socket")
		conns[i], err = net.FileConn(f)
		_ = f.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return conns[0], conns[1], nil
}

// peakMiB is the most memory this process has used. On Linux the resource usage
// also covers the parent it was forked from, so the kernel's own mark is read.
func peakMiB() (int64, error) {
	if runtime.GOOS == "linux" {
		status, err := os.ReadFile("/proc/self/status")
		if err != nil {
			return 0, err
		}
		for line := range strings.Lines(string(status)) {
			var kib int64
			if n, _ := fmt.Sscanf(line, "VmHWM: %d kB", &kib); n == 1 {
				return kib >> 10, nil
			}
		}
		return 0, fmt.Errorf("no VmHWM in /proc/self/status")
	}
	var usage syscall.Rusage
	err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return int64(usage.Maxrss) >> 20, err
}

func TestStalledClientNeverSlowsTheWorker(t *testing.T) {
	mib := 256
	if text := os.Getenv(loadEnv); text != "" {
		var err error
		if mib, err = strconv.Atoi(text); err != nil || mib < 256 {
			t.Fatalf("%s=%q is not a size of at least 256", loadEnv, text)
		}
	}
	run := func(mode string) loadReport {
		dir := filepath.Join(t.TempDir(), mode)
		cmd := helperCommand(mode, dir, strconv.Itoa(mib<<20))
		// A worker that waits for the client would wait for ever.
		timer := time.AfterFunc(3*time.Minute, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		var report loadReport
		if err := json.Unmarshal(out, &report); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d MiB %s: worker done in %v, reader peak %d MiB, delivered %d, skipped %d", mib, mode, report.Took, report.PeakMiB, report.Delivered, report.Skipped)
		got := mustLoad(t, dir)
		if got.State != Finished || *got.ExitCode != 0 || string(got.Final) != finalRecord || got.Stdout.Cut || got.Stdout.Stopped {
			t.Fatalf("%s: state %q exit %v final %q cut %v", mode, got.State, got.ExitCode, got.Final, got.Stdout.Cut)
		}
		if len(got.Stdout.Head) != 8<<20 || len(got.Stdout.Tail) <= 1<<20 || got.Stdout.Written < int64(mib)<<20 {
			t.Fatalf("%s: head %d tail %d written %d", mode, len(got.Stdout.Head), len(got.Stdout.Tail), got.Stdout.Written)
		}
		return report
	}
	alone, stalled := run("host-alone"), run("host-stalled")
	if stalled.Sent > ViewLimit {
		t.Fatalf("the client took %d bytes while it should have been stalled", stalled.Sent)
	}
	if stalled.Skipped == 0 || stalled.Delivered+stalled.Skipped != stalled.Lines {
		t.Errorf("delivered %d and skipped %d of %d lines", stalled.Delivered, stalled.Skipped, stalled.Lines)
	}
	if stalled.Last != finalRecord {
		t.Errorf("the client's last line is %.80q", stalled.Last)
	}
	// A direct write would never end, so the bound only has to be clear of
	// the noise of a busy machine.
	if limit := 3*alone.Took + 5*time.Second; stalled.Took > limit {
		t.Errorf("the worker took %v with a stalled client and %v without", stalled.Took, alone.Took)
	}
	// Keeping everything for the client would need all of the output. The bound
	// leaves room for the race detector, which multiplies memory use.
	if extra := stalled.PeakMiB - alone.PeakMiB; extra > 128 {
		t.Errorf("a stalled client cost %d MiB", extra)
	}
}

func TestResultSurvivesAKill(t *testing.T) {
	for _, mode := range []string{"crash-before-result", "crash-after-result"} {
		dir := filepath.Join(t.TempDir(), mode)
		cmd := helperCommand(mode, dir)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(out).ReadString('\n')
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if err != nil || line != "ready\n" {
			t.Fatalf("%s: helper said %q, %v", mode, line, err)
		}
		got := mustLoad(t, dir)
		if string(got.Final) != finalRecord || got.FinalInHead || got.Stdout.Cut {
			t.Errorf("%s: final %q in head %v cut %v", mode, got.Final, got.FinalInHead, got.Stdout.Cut)
		}
		if mode == "crash-after-result" {
			if got.State != Finished || got.ExitCode == nil || *got.ExitCode != 5 {
				t.Errorf("%s: state %q exit %v", mode, got.State, got.ExitCode)
			}
		} else if got.State != Unfinished || got.ExitCode != nil {
			t.Errorf("%s: state %q exit %v", mode, got.State, got.ExitCode)
		}
	}
}
