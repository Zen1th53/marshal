package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const registryPath = "/registry/v1/latest/registry.json"

// serve answers for the registry until ctx ends.
func serve(ctx context.Context, k *kit, address string, out io.Writer) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: registryHandler(k.dir), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	_, _ = fmt.Fprintf(out, "http://%s%s\n", listener.Addr(), registryPath)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// registryHandler reads the kit at each request.
func registryHandler(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, err := openKit(dir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		k.record("registry", map[string]any{"method": r.Method, "path": r.URL.Path, "network": k.Network, "answer": k.Registry.Answer})
		switch {
		case k.Network == "down":
			panic(http.ErrAbortHandler) // the connection breaks without an answer
		case r.URL.Path != registryPath:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch k.Registry.Answer {
		case "error":
			http.Error(w, "the registry is out of order", http.StatusBadGateway)
			return
		case "broken":
			_, _ = io.WriteString(w, `{"version":"1.0.0","agents":[{"id":"cla`)
			return
		case "silent":
			<-r.Context().Done()
			return
		}
		raw, err := json.Marshal(k.index())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if k.Registry.Answer == "huge" { // still good JSON, and more than 16 MiB
			_, _ = io.WriteString(w, strings.Repeat(" ", 17<<20))
		}
		_, _ = w.Write(raw)
	})
}

// index is the registry's file with the two adapters.
func (k *kit) index() map[string]any {
	agents := []any{}
	for _, name := range []string{acptest.Claude, acptest.Codex} {
		p, ok := k.Adapters[name]
		if !ok || p.Registry == "" {
			continue
		}
		pkg, _, _ := acptest.Package(name)
		agents = append(agents, map[string]any{
			"id": registryIDs[name], "name": name, "version": p.Registry, "description": "stand-in",
			"distribution": map[string]any{"npx": map[string]any{"package": pkg + "@" + p.Registry}},
		})
	}
	return map[string]any{"version": "1.0.0", "agents": agents, "extensions": []any{}}
}
