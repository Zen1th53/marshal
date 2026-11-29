package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalRelayIgnoresProviderPath(t *testing.T) {
	expected, err := TrustedTerminalRelayBinary()
	if err != nil {
		t.Skip("trusted relay is not installed")
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "socat"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	actual, err := TrustedTerminalRelayBinary()
	if err != nil || actual != expected {
		t.Fatalf("provider PATH replaced trusted relay: %q %v", actual, err)
	}
}
