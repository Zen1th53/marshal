package marshal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/Zen1th53/marshal/internal/install"
)

// Run carries out one command line and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	// An engine starts this program for its tools; stdout is theirs alone then.
	if asked, err := serveTools(args, os.Stdin, stdout); asked {
		if err != nil {
			fmt.Fprintln(stderr, "marshal:", err)
			return 1
		}
		return 0
	}
	switch {
	case len(args) == 0:
		// Keep SIGPIPE covered through shutdown and any final diagnostics.
		ctx, release := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
		defer release()
		if err := start(ctx, stdout); err != nil {
			fmt.Fprintln(stderr, "marshal:", err)
			if there := (*openedElsewhere)(nil); errors.As(err, &there) && there.link != "" {
				fmt.Fprintf(stdout, "Its page is at %s\nThis link opens one page, within five minutes.\n", there.link)
			}
			return 1
		}
		return 0
	case len(args) == 1 && args[0] == "version":
		fmt.Fprintln(stdout, "marshal", version())
		return 0
	case len(args) <= 2 && args[0] == "tree":
		return showTree(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: marshal, marshal tree [address] or marshal version")
	return 2
}

func showTree(address []string, stdout, stderr io.Writer) int {
	nodes, err := loadTree(newHeads().describe())
	if err != nil {
		fmt.Fprintln(stderr, "marshal tree:", err)
		return 1
	}
	if len(address) == 0 {
		printTree(stdout, nodes)
		return 0
	}
	if !printNode(stdout, nodes, address[0]) {
		fmt.Fprintf(stderr, "marshal tree: no node has the address %q\n", address[0])
		return 1
	}
	return 0
}

// version is what the build says about itself.
func version() string { return install.New().VersionLine() }

// start opens the project in the current folder and shows its windows until the
// user leaves or the program is told to stop.
func start(parent context.Context, stdout io.Writer) error {
	port, err := webPort(os.Getenv("MARSHAL_WEB_ADDR"))
	if err != nil {
		return err
	}
	state := os.Getenv(stateVariable)
	if state != "" {
		if state, err = filepath.Abs(state); err != nil {
			return err
		}
	}
	ctx, stop := context.WithCancel(parent)
	defer stop()
	if watchInput(os.Stdin) {
		go readStop(os.Stdin, stop)
	}
	show := func(ctx context.Context, r *root, again bool) error { return r.show(ctx, again, stdout) }
	confirmed := os.Getenv("MARSHAL_TRUSTED_FOLDER")
	os.Unsetenv("MARSHAL_TRUSTED_FOLDER")
	return program{ask: askTrust(port, stdout), confirmed: confirmed, state: state, port: port, heads: newHeads, show: show}.run(ctx)
}

// show shows the windows until ctx ends or the user leaves.
func (r *root) show(ctx context.Context, again bool, stdout io.Writer) error {
	go func() { // it can take some seconds
		if left := r.engines.EndLeftovers(); left > 0 {
			r.note("engines", fmt.Sprintf("Marshal ended %d programs of engines that an earlier start had left behind.", left))
		}
	}()
	watching, unwatch := context.WithCancel(ctx)
	over := make(chan struct{})
	go func() {
		defer close(over)
		r.computer.watch(watching, r.opened, r.heatGuard)
	}()
	defer func() { // it has a program of its own, which is not to be left behind
		unwatch()
		<-over
	}()

	r.beside.Go(r.openEarly)

	var browse func(string) error
	if os.Getenv("MARSHAL_WEB_OPEN") != "0" {
		browse = openBrowser
		if now, _ := r.settings.Values(); now.OpenWeb && !again && !r.askedTrust { // the values are good also with an error; a page that is open opens again by itself
			if link, err := r.window.Link(); err == nil {
				_ = browse(link) // without a browser Marshal works all the same
			}
		}
	}
	r.terminal.Connect(r.needsOfTerminal(browse))
	window, leave := r.lifeOfWindow(ctx)
	defer leave()
	if r.terminal.Run(window) == nil {
		return nil
	}
	// The question already gave this page a link.
	if r.askedTrust {
		<-ctx.Done()
		return nil
	}
	// There is no terminal to show a window in: only the Web window is served.
	link, err := r.window.Link()
	if err != nil {
		return err
	}
	// A writer can report a broken pipe even without delivering SIGPIPE.
	if errors.Is(tellLink(stdout, link), syscall.EPIPE) {
		return nil
	}
	<-ctx.Done()
	return nil
}

// lifeOfWindow ends with ctx, but only after the work branch was told that Marshal closes:
// the end of the window stops the work that it began, which the user did not stop.
func (r *root) lifeOfWindow(ctx context.Context) (context.Context, context.CancelFunc) {
	window, leave := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		r.closingWork()
		leave()
	})
	return window, func() { stop(); leave() }
}

// webPort is the port in MARSHAL_WEB_ADDR; without one any free port is taken.
// The Web window is only ever served to this computer.
func webPort(address string) (int, error) {
	if address == "" {
		return 0, nil
	}
	host, text, err := net.SplitHostPort(address)
	port, bad := strconv.ParseUint(text, 10, 16)
	if err != nil || bad != nil || host != "127.0.0.1" && host != "localhost" {
		return 0, errors.New("MARSHAL_WEB_ADDR has to be 127.0.0.1 and a port, such as 127.0.0.1:8080")
	}
	return int(port), nil
}

// readStop runs once for the whole launch, including changes of project.
// Ignore unrelated lines without letting an oversized line disable shutdown.
func readStop(in *os.File, stop func()) {
	reader := bufio.NewReader(in)
	continued := false
	for {
		line, err := reader.ReadSlice('\n')
		if !continued && (string(line) == "stop\n" || string(line) == "stop\r\n") {
			stop()
			return
		}
		continued = err == bufio.ErrBufferFull
		if err != nil && !continued {
			if err == io.EOF {
				stop()
			}
			return
		}
	}
}
