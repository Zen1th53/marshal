//go:build !governed

package sessionmcp

// codexWorkersMayRead is on: nobody can answer a worker of "codex exec",
// which refuses a tool that would need an approval.
const codexWorkersMayRead = true
