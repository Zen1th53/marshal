package workerlaunch

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var workerSockets = struct {
	sync.Mutex
	paths      map[string]int
	identities map[string]os.FileInfo
	scoped     map[string]string
}{paths: make(map[string]int), identities: make(map[string]os.FileInfo), scoped: make(map[string]string)}

// RegisterWorkerSocket grants subsequently prepared workers access to a trusted
// worker-protocol listener. Call only from the host after creating the listener;
// never register operator endpoints or paths supplied by a worker. The returned
// function removes the grant for subsequent launches when the listener stops.
func RegisterWorkerSocket(path string) (func(), error) {
	return registerWorkerSocket(path, false)
}

// RegisterCodexMCPSocket permits an exact, host-created relay only in the
// Codex launch whose MCP argv selects it.
func RegisterCodexMCPSocket(path string) (func(), error) {
	return registerWorkerSocket(path, true)
}

func registerWorkerSocket(path string, scoped bool) (func(), error) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("worker transport must be a listening Unix socket")
	}
	credential, err := CredentialPath()
	if err != nil {
		return nil, err
	}
	directory, err := filepath.EvalSymlinks(filepath.Dir(credential))
	if os.IsNotExist(err) {
		// A worker API may start before operator credentials are created.
		var home string
		home, err = filepath.EvalSymlinks(filepath.Dir(filepath.Dir(credential)))
		directory = filepath.Join(home, filepath.Base(filepath.Dir(credential)))
	}
	if err != nil {
		return nil, err
	}
	if relative, err := filepath.Rel(directory, canonical); err != nil || (relative != ".." && !strings.HasPrefix(relative, "../")) {
		return nil, fmt.Errorf("operator transport cannot be a worker socket")
	}
	for _, fallbackDir := range operatorSocketFallbackDirectories() {
		if relative, err := filepath.Rel(fallbackDir, canonical); err != nil || (relative != ".." && !strings.HasPrefix(relative, "../")) {
			return nil, fmt.Errorf("operator transport cannot be a worker socket")
		}
	}
	workerSockets.Lock()
	if original, ok := workerSockets.identities[canonical]; ok && (!os.SameFile(original, info) || (workerSockets.scoped[canonical] != "") != scoped) {
		workerSockets.Unlock()
		return nil, fmt.Errorf("worker endpoint changed while registered")
	}
	workerSockets.identities[canonical] = info
	workerSockets.paths[canonical]++
	if scoped {
		workerSockets.scoped[canonical] = canonical
	}
	workerSockets.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			workerSockets.Lock()
			defer workerSockets.Unlock()
			workerSockets.paths[canonical]--
			if workerSockets.paths[canonical] == 0 {
				delete(workerSockets.paths, canonical)
				delete(workerSockets.identities, canonical)
				delete(workerSockets.scoped, canonical)
			}
		})
	}, nil
}

func allowedWorkerSockets() []string {
	workerSockets.Lock()
	defer workerSockets.Unlock()
	paths := make([]string, 0, len(workerSockets.paths))
	for path := range workerSockets.paths {
		if workerSockets.scoped[path] == "" {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths
}
