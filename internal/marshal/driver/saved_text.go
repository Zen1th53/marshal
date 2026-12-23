package driver

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/redaction"
)

const (
	// savedTextWait is how long plain text waits for more of it. A value, such
	// as a private key, can span lines, and only the whole of it is recognised.
	savedTextWait = 2 * time.Second
	savedTextMax  = 64 << 10
	// savedLineMax is the longest line that is kept: a longer one does not fit
	// in what is kept of a stream either.
	savedLineMax = maxStream
	// savedTextQueue bounds the output that waits for the masking, which is
	// slower than a worker can print. Past it the worker waits: nothing is lost.
	savedTextQueue = 2 * maxStream
	// savedTextPart is about how much is masked and written at a time.
	savedTextPart = 256 << 10

	savedLineLeftOut = "[A line is left out here: it was too long.]"
)

// savedText masks secrets and e-mail addresses in a worker's output before it
// is written to the attempt's files. A line of JSON stays valid JSON, so that
// recovery reads the saved output like the live one.
//
// Write takes a copy and never fails. The masking runs beside the worker.
type savedText struct {
	to   io.Writer
	done chan struct{}

	mu     sync.Mutex
	change *sync.Cond
	text   []byte
	line   int       // where the last, unfinished line of text starts
	ends   []int     // text up to each of these is complete and can be masked
	at     time.Time // when text last grew
	busy   int       // the size of the part that is being masked
	skip   bool      // the rest of a line that is too long is left out
	ended  bool
}

func newSavedText(to io.Writer) *savedText {
	s := &savedText{to: to, done: make(chan struct{})}
	s.change = sync.NewCond(&s.mu)
	go s.run()
	return s
}

func (s *savedText) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for rest := p; len(rest) > 0; {
		for !s.ended && len(s.text)+s.busy >= savedTextQueue {
			s.change.Wait()
		}
		if s.ended {
			break // after the end, as from a tool that outlived the worker
		}
		piece := rest[:min(len(rest), 64<<10)]
		s.add(piece)
		rest = rest[len(piece):]
		s.change.Broadcast()
	}
	return len(p), nil
}

func (s *savedText) add(p []byte) {
	s.at = time.Now()
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p[:i+1]
		if i < 0 {
			part = p
		}
		p = p[len(part):]
		if !s.skip {
			s.text = append(s.text, part...)
			if len(s.text)-s.line > savedLineMax+1 {
				s.text, s.skip = append(s.text[:s.line], savedLineLeftOut...), true
			}
		}
		if i < 0 {
			return
		}
		if s.skip {
			s.text, s.skip = append(s.text, '\n'), false
		}
		// A line of JSON is complete in itself, and it ends the plain text
		// before it. Plain text goes on with what follows.
		done := 0
		if len(s.ends) > 0 {
			done = s.ends[len(s.ends)-1]
		}
		if jsonLine(s.text[s.line:]) || len(s.text)-done > savedTextMax {
			s.ends = append(s.ends, len(s.text))
		}
		s.line = len(s.text)
	}
}

func jsonLine(line []byte) bool {
	line = bytes.TrimSpace(line)
	return len(line) > 0 && (line[0] == '{' || line[0] == '[') && json.Valid(line)
}

// end writes the rest and returns when everything is written.
func (s *savedText) end() {
	s.mu.Lock()
	s.ended = true
	s.change.Broadcast()
	s.mu.Unlock()
	<-s.done
}

func (s *savedText) run() {
	defer close(s.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	inKey := false // the last part ended inside a private key
	for {
		part := s.take()
		if part == "" {
			if s.ended {
				return
			}
			s.wait()
			continue
		}
		s.busy = len(part)
		s.mu.Unlock()
		var masked string
		masked, inKey = maskSavedPart(part, inKey)
		_, _ = io.WriteString(s.to, masked)
		s.mu.Lock()
		s.busy = 0
		s.change.Broadcast()
	}
}

// maskSavedPart masks one part. A private key that goes on in the next part is
// masked in both: each half gets the line that it lacks for the masking.
func maskSavedPart(part string, inKey bool) (masked string, goesOn bool) {
	const begin, end = "-----BEGIN PRIVATE KEY-----\n", "-----END PRIVATE KEY-----\n"
	text := part
	if inKey {
		text = begin + part
	}
	goesOn, body := redaction.OpenPrivateKey(text)
	if body {
		text += end
	}
	masked = redaction.SecretsAndEmails(text)
	if inKey {
		// The mark of this key was written with the part before.
		masked = strings.TrimPrefix(masked, redaction.SecretsAndEmails(begin))
	}
	return masked, goesOn
}

// wait returns when there can be more to write.
func (s *savedText) wait() {
	if s.line > 0 { // plain text that may go on
		timer := time.AfterFunc(max(time.Until(s.at.Add(savedTextWait)), time.Millisecond), func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.change.Broadcast()
		})
		defer timer.Stop()
	}
	s.change.Wait()
}

// take removes the text that can be masked now.
func (s *savedText) take() string {
	n, taken := 0, 0
	for taken < len(s.ends) && n < savedTextPart {
		n = s.ends[taken]
		taken++
	}
	switch {
	case n > 0:
	case s.ended:
		n = len(s.text)
	case time.Since(s.at) >= savedTextWait:
		n = s.line
	}
	part := string(s.text[:n])
	s.text = s.text[n:]
	if len(s.text) == 0 {
		s.text = nil
	}
	s.line = max(s.line-n, 0)
	s.ends = s.ends[taken:]
	for i := range s.ends {
		s.ends[i] -= n
	}
	return part
}
