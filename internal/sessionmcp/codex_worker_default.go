//go:build governed

package sessionmcp

// codexWorkersMayRead is off: the launches of this edition carry no tool
// approval, and a governed worker of Codex asks for none.
const codexWorkersMayRead = false
