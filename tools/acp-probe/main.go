// Command acp-probe lets Marshal's installer fetch a real ACP adapter and lets
// Marshal's ACP core open a session with it. It is for a throwaway box: it
// downloads and starts programs of others. It never signs in and never sends a
// message to a model.
//
// Each step is one JSON line on the output, with the milliseconds since the
// start. With -wire every line between Marshal and the adapter is kept.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/acpadapter"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

var (
	id       = flag.String("id", "codex", "the adapter: claude or codex")
	fetch    = flag.Bool("fetch", false, "fetch the registry first, also when the saved copy is fresh")
	tested   = flag.Bool("tested", false, "stay on the tested version")
	retry    = flag.Bool("retry", false, "try a version again that failed before")
	noAsk    = flag.Bool("install-only", false, "stop when the adapter can be started")
	confirm  = flag.String("confirm", "opened", "when the version is taken into use: opened, or always after the first answer")
	mode     = flag.String("mode", "", "the mode of the session, set as a choice of the launch")
	wire     = flag.String("wire", "", "the file for every line on the wire")
	hold     = flag.Duration("hold", 0, "how long the session stays open")
	dir      = flag.String("dir", "", "the folder of the session")
	greet    = flag.Bool("greet-only", false, "open no session: start the adapter, greet it, wait for -hold and end it")
	extraEnv = flag.String("env", "", "more variables for the adapter, NAME=VALUE with commas")
)

func main() {
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		say("failed", map[string]any{"error": err.Error()})
		os.Exit(1)
	}
}

var (
	began = time.Now()
	out   sync.Mutex
)

func say(step string, more map[string]any) {
	line := map[string]any{"ms": time.Since(began).Milliseconds(), "step": step}
	for k, v := range more {
		line[k] = v
	}
	data, _ := json.Marshal(line)
	out.Lock()
	defer out.Unlock()
	fmt.Println(string(data))
}

func run(ctx context.Context) error {
	m, err := acpadapter.New("acp-probe")
	if err != nil {
		return err
	}
	if *fetch {
		err := m.Refresh(ctx, true)
		say("registry", map[string]any{"error": text(err)})
	}
	options := acpadapter.Options{Retry: *retry, Progress: func(p acpadapter.Progress) {
		say("progress", map[string]any{"title": p.Title, "line": p.Line})
	}}
	if *tested {
		options.Policy = acpadapter.StayOnTested
	}
	l, err := m.Launch(ctx, acpadapter.ID(*id), options)
	var problem *acpadapter.Problem
	if errors.As(err, &problem) {
		say("direct connection", map[string]any{"reason": problem.Reason, "line": problem.Line()})
		return nil
	}
	if err != nil {
		return err
	}
	defer l.Close()
	say("launch", map[string]any{"version": l.Version, "binary": l.Binary, "command": l.Command, "env": l.Env, "notices": l.Notices})
	status(m, "after the installer")
	if *noAsk {
		return nil
	}

	recorder := &runner{answered: make(chan struct{})}
	if *wire != "" {
		if recorder.file, err = os.Create(*wire); err != nil {
			return err
		}
		defer recorder.file.Close()
	}
	set := acp.Options{
		Name: l.Adapter.Name, Provider: *id, Command: l.Command, Version: "acp-probe",
		SystemPrompt: "Answer briefly.", Repeat: true, Questions: true, Copies: true, ReadsAccount: true,
		Steer: acp.SessionSteering(l.Adapter.Name),
		Limits: &acp.Limits{Main: map[string]string{"claude": "plan", "codex": "codex"}[*id], From: "acp-probe",
			Changed: func(q usage.Quota) { say("limits", map[string]any{"quota": q}) }},
	}
	if *mode != "" {
		set.Choices = []chattransport.Choice{{Option: "mode", Value: *mode}}
	}
	session := acp.New(set, chattransport.DriverOptions{Runner: recorder})
	go func() {
		for o := range session.Events() {
			say("event", map[string]any{"event": o})
		}
	}()
	folder := *dir
	if folder == "" {
		if folder, err = os.MkdirTemp("", "acp-probe-"); err != nil {
			return err
		}
		defer os.RemoveAll(folder)
	}
	env := append(workerenv.Safe(os.Environ(), nil), l.Env...)
	if *extraEnv != "" {
		env = append(env, strings.Split(*extraEnv, ",")...)
	}
	start, end := context.WithTimeout(ctx, 90*time.Second)
	defer end()
	if *greet {
		return greetOnly(ctx, recorder, l.Binary, folder, l.Command, env)
	}
	err = session.Start(start, chattransport.Session{Binary: l.Binary, Dir: folder, Env: env})
	say("session", map[string]any{"error": text(err), "needs a sign-in": errors.Is(err, acp.ErrSignIn), "capabilities": session.Capabilities()})
	select {
	case <-recorder.answered:
		say("greeting", map[string]any{"after ms": recorder.greeting.Milliseconds()})
	default:
		say("no greeting", nil)
	}
	switch {
	case err == nil, *confirm == "always" && errors.Is(err, acp.ErrSignIn):
		say("confirm", map[string]any{"error": text(l.Confirm())})
	case errors.Is(err, acp.ErrSignIn):
	default:
		line, bad := l.Reject(err)
		say("reject", map[string]any{"line": line, "error": text(bad), "explained": l.Explain(err)})
	}
	status(m, "after the session")
	if *hold > 0 {
		select {
		case <-time.After(*hold):
		case <-ctx.Done():
		}
	}
	say("closed", map[string]any{"error": text(session.Close())})
	return nil
}

// greetOnly keeps an adapter running that refuses every session.
func greetOnly(ctx context.Context, r *runner, binary, dir string, args, env []string) error {
	p, err := r.Start(context.WithoutCancel(ctx), binary, dir, args, env)
	if err != nil {
		return err
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
	_, err = io.WriteString(p.Stdin(), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`+"\n")
	if err != nil {
		return errors.Join(err, p.Kill())
	}
	select {
	case <-time.After(*hold):
	case <-ctx.Done():
	}
	err = p.Kill()
	say("killed", map[string]any{"error": text(err), "end": text(p.Wait())})
	return nil
}

func status(m *acpadapter.Manager, when string) {
	s, err := m.Status(acpadapter.ID(*id), acpadapter.FollowRegistry)
	say("status", map[string]any{"when": when, "installed": s.Installed, "previous": s.Previous, "available": s.Available, "error": text(err)})
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// runner starts real processes and writes down what goes in and comes out.
type runner struct {
	chattransport.ExecRunner
	file     *os.File
	mu       sync.Mutex
	once     sync.Once
	greeting time.Duration
	answered chan struct{}
}

func (r *runner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	at := time.Now()
	p, err := r.ExecRunner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	first := func() {
		r.once.Do(func() { r.greeting = time.Since(at); close(r.answered) })
	}
	return &process{Process: p,
		in:  &tap{WriteCloser: p.Stdin(), keep: r.keeper("marshal", nil)},
		out: io.TeeReader(p.Stdout(), r.keeper("adapter", first)),
	}, nil
}

type process struct {
	chattransport.Process
	in  io.WriteCloser
	out io.Reader
}

func (p *process) Stdin() io.WriteCloser { return p.in }
func (p *process) Stdout() io.Reader     { return p.out }

type tap struct {
	io.WriteCloser
	keep io.Writer
}

func (t *tap) Write(p []byte) (int, error) {
	n, err := t.WriteCloser.Write(p)
	_, _ = t.keep.Write(p[:n])
	return n, err
}

// keeper writes whole lines to the file, each with its sender and time.
func (r *runner) keeper(from string, first func()) io.Writer {
	return &keeper{r: r, from: from, first: first}
}

type keeper struct {
	r     *runner
	from  string
	first func()
	part  []byte
}

func (k *keeper) Write(p []byte) (int, error) {
	k.part = append(k.part, p...)
	for {
		at := bytes.IndexByte(k.part, '\n')
		if at < 0 {
			return len(p), nil
		}
		line := bytes.Clone(k.part[:at])
		k.part = k.part[at+1:]
		if k.first != nil {
			k.first()
		}
		if k.r.file == nil {
			continue
		}
		var message any = json.RawMessage(line)
		if !json.Valid(line) {
			message = string(line)
		}
		data, _ := json.Marshal(map[string]any{"ms": time.Since(began).Milliseconds(), "from": k.from, "message": message})
		k.r.mu.Lock()
		_, _ = k.r.file.Write(append(data, '\n'))
		k.r.mu.Unlock()
	}
}
