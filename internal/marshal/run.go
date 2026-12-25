package marshal

import (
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

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/project"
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
		if err := start(stdout); err != nil {
			fmt.Fprintln(stderr, "marshal:", err)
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
func start(stdout io.Writer) error {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	show := func(ctx context.Context, r *root, again bool) error { return r.show(ctx, again, stdout) }
	return program{state: state, port: port, heads: newHeads, show: show}.run(ctx)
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
		r.computer.watch(watching, r.opened, func() project.HeatGuard {
			chosen, _ := r.project.HeatGuard() // the usual one with an error
			return chosen
		})
	}()
	defer func() { // it has a program of its own, which is not to be left behind
		unwatch()
		<-over
	}()

	r.beside.Go(r.openEarly)

	var browse func(string) error
	if os.Getenv("MARSHAL_WEB_OPEN") != "0" {
		browse = openBrowser
		if now, _ := r.settings.Values(); now.OpenWeb && !again && r.other == "" { // the values are good also with an error; a page that is open opens again by itself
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
	// There is no terminal to show a window in: only the Web window is served.
	link, err := r.window.Link()
	if err != nil {
		return err
	}
	if r.other != "" {
		fmt.Fprintf(stdout, "%s\nIts page is at %s\nThis link opens one page, within five minutes.\n", isOpenElsewhere, r.other)
		return nil
	}
	if is, _ := openElsewhere(r.opened); is {
		fmt.Fprintln(stdout, isOpenElsewhere)
	}
	fmt.Fprintf(stdout, "Marshal is open at %s\nThis link opens one page, within five minutes.\n", link)
	<-ctx.Done()
	return nil
}

// openEarly keeps the engine that a new conversation begins with open beside the windows, so
// that no first message waits for its start: from the moment that engine has told what it
// offers, and again after each reply, since a new conversation takes the one that waits.
// After a change of a setting it is opened anew: an open session keeps the account and the
// services that it began with.
func (r *root) openEarly() {
	changes := r.settings.Watch(r.life)
	prepare := func() { r.conversation.Prepare(conversation.Message{Engine: r.startOrLeading().Engine}) }
	for {
		all, coming, err := r.offersSoon(r.life)
		if err != nil { // the windows say why; the end of a first reply shows that it works now
			break
		}
		if !coming || len(all) > 0 && all[0].models.Read { // it stands first, and nobody waits for the others
			prepare()
			break
		}
	}
	news := r.conversation.Watch(r.life)
	for {
		select {
		case _, more := <-changes:
			if !more {
				return
			}
			if r.conversation.Unprepare() {
				prepare()
			}
		case n, more := <-news:
			if !more {
				return
			}
			if n.Kind == conversation.NewsEnded {
				prepare()
			}
		}
	}
}

// lifeOfWindow ends with ctx, but only after the work branch was told that Marshal closes:
// the end of the window stops the work that it began, which the user did not stop.
func (r *root) lifeOfWindow(ctx context.Context) (context.Context, context.CancelFunc) {
	window, leave := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		r.work.Closing()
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
