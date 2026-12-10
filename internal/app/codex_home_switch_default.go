//go:build governed

package app

// codexHomeAutoSwitch: this edition has no automatic failover, so it never
// changes the Codex home by itself; the owner chooses it (codex-home).
const codexHomeAutoSwitch = false
