//go:build linux || darwin

package workerterminal

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
)

type filterKey struct{}

// WithOutputFilter masks what the hosted terminal shows of the worker's
// stdout and stderr. The driver's own observers still get the raw bytes.
func WithOutputFilter(ctx context.Context, f func(string) string) context.Context {
	return context.WithValue(ctx, filterKey{}, f)
}

// maxPendingLine bounds one unterminated line held back for filtering.
const maxPendingLine = 64 << 10

// filterWriter line-buffers a stream and writes each filtered line to w.
type filterWriter struct {
	w       io.Writer
	mu      *sync.Mutex
	f       func(string) string
	pending []byte
}

func newFilterWriter(w io.Writer, mu *sync.Mutex, f func(string) string) *filterWriter {
	return &filterWriter{w: w, mu: mu, f: f}
}

func (fw *filterWriter) emit(s string) {
	if s == "" {
		return
	}
	fw.mu.Lock()
	defer fw.mu.Unlock()
	_, _ = io.WriteString(fw.w, maskOutsideEscapes(s, fw.f)) // a closed PTY is not the worker's failure
}

// escapeEnd returns the end index of the escape sequence starting at s[i]
// (s[i] is ESC), or -1 when it is malformed or unterminated.
func escapeEnd(s string, i int) int {
	if i+1 >= len(s) {
		return -1
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x3f {
			j++
		}
		if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7e {
			return j + 1
		}
		return -1
	case ']':
		for j := i + 2; j < len(s); j++ {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		}
		return -1
	}
	return i + 2
}

// maskOutsideEscapes applies f to each run of text between escape
// sequences and copies the escape sequences unchanged.
func maskOutsideEscapes(s string, f func(string) string) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			i++
			continue
		}
		end := escapeEnd(s, i)
		if end < 0 {
			i++
			continue
		}
		if i > start {
			b.WriteString(f(s[start:i]))
		}
		b.WriteString(s[i:end])
		i, start = end, end
	}
	if start < len(s) {
		b.WriteString(f(s[start:]))
	}
	return b.String()
}

// Write never fails: it must not break the worker's own buffer.
func (fw *filterWriter) Write(p []byte) (int, error) {
	fw.pending = append(fw.pending, p...)
	for {
		if i := bytes.IndexByte(fw.pending, '\n'); i >= 0 && i < maxPendingLine {
			fw.emit(string(fw.pending[:i+1]))
			fw.pending = fw.pending[i+1:]
			continue
		}
		if len(fw.pending) <= maxPendingLine {
			break
		}
		cut := bytes.LastIndexAny(fw.pending[:maxPendingLine], " \t,") + 1
		if cut == 0 {
			cut = maxPendingLine
		}
		fw.emit(string(fw.pending[:cut]))
		fw.pending = fw.pending[cut:]
	}
	return len(p), nil
}

// Flush writes whatever partial line is still pending.
func (fw *filterWriter) Flush() {
	fw.emit(string(fw.pending))
	fw.pending = nil
}
