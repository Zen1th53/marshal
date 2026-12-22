//go:build marshal_pty_test

package cli

// The PTY harness owns the controlling terminal and tests native input directly.
// Only its explicitly tagged binary keeps the project in this process. Release
// builds always open the Board as a window of the background Marshal.
const directPTYTest = true
