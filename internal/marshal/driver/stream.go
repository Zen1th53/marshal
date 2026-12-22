package driver

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerlog"
)

// maxTerminalRecord bounds the final record of a worker's stream, which is
// kept apart from the bounded head so a long stream cannot evict it.
const maxTerminalRecord = 1 << 20

// streamBuffer keeps the first limit bytes of a worker's stream, as
// capBuffer does, and separately the most recent tail of it, so the stream's
// final record survives a stream far longer than the head it keeps.
type streamBuffer struct {
	head    capBuffer
	tail    []byte
	written int64

	observeLine func([]byte)
	line        []byte
	skipLine    bool
}

func newStreamBuffer(limit int) *streamBuffer { return &streamBuffer{head: capBuffer{limit: limit}} }

// recordedStream is the buffer as it was, or as much of it as the files of an
// attempt still show, so that saved output is parsed exactly like live output.
func recordedStream(record workerlog.Record) *streamBuffer {
	out := record.Stdout
	b := newStreamBuffer(maxStream)
	_, _ = b.head.Write(out.Head)
	b.written = max(out.Written, int64(len(out.Head)))
	b.head.dropped = b.written - int64(b.head.buf.Len())
	switch {
	case record.State == workerlog.Finished && (out.Cut || out.Stopped):
		// The files lost the end; the final record was stored apart from them.
		b.tail = append([]byte{'\n'}, record.Final...)
	case len(out.Tail) == 0:
		b.tail = out.Head
	case out.TailOffset == int64(len(out.Head)):
		b.tail = slices.Concat(out.Head, out.Tail)
	default:
		b.tail = out.Tail
	}
	return b
}

func (b *streamBuffer) Write(p []byte) (int, error) {
	_, _ = b.head.Write(p)
	b.written += int64(len(p))
	b.tail = append(b.tail, p...)
	if len(b.tail) > 2*(maxTerminalRecord+1) {
		b.tail = append([]byte(nil), b.tail[len(b.tail)-(maxTerminalRecord+1):]...)
	}
	if b.observeLine != nil {
		for rest := p; len(rest) > 0; {
			line, next, complete := bytes.Cut(rest, []byte{'\n'})
			if !b.skipLine {
				if len(b.line)+len(line) > maxTerminalRecord {
					b.skipLine = true
				} else {
					b.line = append(b.line, line...)
				}
			}
			if complete {
				b.flushLine()
			}
			rest = next
		}
	}
	return len(p), nil
}

func (b *streamBuffer) flushLine() {
	if !b.skipLine && len(b.line) > 0 {
		b.observeLine(b.line)
	}
	b.line = b.line[:0]
	b.skipLine = false
}

// String is the kept head with its truncation stated, for the output record.
func (b *streamBuffer) String() string { return b.head.String() }

// terminal returns the stream's final complete record, or false when it is
// longer than maxTerminalRecord.
// It also reports whether the record lies wholly inside the kept head.
func (b *streamBuffer) terminal() (record []byte, inHead, ok bool) {
	t := bytes.TrimRight(b.tail, "\r\n\t ")
	end := b.written - int64(len(b.tail)-len(t))
	i := bytes.LastIndexByte(t, '\n')
	if i < 0 && b.written > int64(len(b.tail)) {
		return nil, false, false
	}
	record = t[i+1:]
	if len(record) > maxTerminalRecord {
		return nil, false, false
	}
	return record, end <= int64(b.head.buf.Len()), true
}

// finalReply prefers a provider's terminal reply. Providers that end with
// metadata can put the reply on an earlier line. When stdout was truncated,
// only look for those lines in the retained tail, since the head could end
// with an intermediate message from much earlier in the task.
func (b *streamBuffer) finalReply(provider string) string {
	if record, _, ok := b.terminal(); ok {
		if reply := parseReplyRecord(provider, record); reply != "" {
			return reply
		}
	}
	stream := b.head.Bytes()
	if b.head.dropped > 0 {
		stream = b.tail
		if b.written > int64(len(stream)) {
			_, stream, _ = bytes.Cut(stream, []byte{'\n'})
		}
	}
	for len(stream) > 0 {
		i := bytes.LastIndexByte(stream, '\n')
		if reply := parseReplyRecord(provider, stream[i+1:]); reply != "" {
			return reply
		}
		if i < 0 {
			break
		}
		stream = stream[:i]
	}
	return ""
}

func parseReplyRecord(provider string, line []byte) string {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || len(line) > maxTerminalRecord {
		return ""
	}
	var event map[string]any
	if json.Unmarshal(line, &event) != nil {
		return ""
	}
	var reply string
	switch provider {
	case "claude":
		if event["type"] == "result" {
			reply, _ = event["result"].(string)
		}
	case "codex":
		item, _ := event["item"].(map[string]any)
		if event["type"] == "item.completed" && item["type"] == "agent_message" {
			reply, _ = item["text"].(string)
		}
	case "agy":
		if event["event"] == "result" {
			result, _ := event["result"].(map[string]any)
			reply, _ = result["response"].(string)
		}
	case "opencode":
		part, _ := event["part"].(map[string]any)
		if event["type"] == "text" {
			reply, _ = part["text"].(string)
		}
	}
	return strings.TrimSpace(reply)
}

// kept is the head, followed by the final record when the head lacks it.
func (b *streamBuffer) kept() []byte {
	if record, inHead, ok := b.terminal(); ok && !inHead {
		return slices.Concat(b.head.Bytes(), []byte{'\n'}, record)
	}
	return b.head.Bytes()
}

// result parses the worker-reported actions and states any limit reached. A
// stream within its cap is parsed whole. Past the cap, the kept head and the
// separately retained final record are parsed, and the hand-in records that
// the stream was limited; a final record that was too long or is not JSON
// makes the hand-in's worker account incomplete, never a guessed one.
func (b *streamBuffer) result(parse func([]byte) []marshal.CommandRecord) ([]marshal.CommandRecord, []model.Limit) {
	if b.head.dropped == 0 {
		return parse(b.head.Bytes()), nil
	}
	limit := model.Limit{Kind: "worker_stream", Subject: "worker stream", ActualBytes: b.written, CapBytes: int64(b.head.limit), Limited: true,
		KeptBytes: int64(b.head.buf.Len()), Action: "The hand-in is judged on git and the re-run checks; the worker's account kept its first records and its final record."}
	stream := append([]byte(nil), b.head.Bytes()...)
	record, inHead, ok := b.terminal()
	if ok && json.Valid(record) {
		if !inHead {
			stream = append(append(stream, '\n'), record...)
			limit.KeptBytes += int64(len(record))
		}
	} else {
		limit.Kind = "worker_stream_incomplete"
		limit.Subject = "final record of the worker stream"
		limit.Action = "The worker's final record was too long or malformed, so its account is incomplete; the hand-in is judged on git and the re-run checks only. Inspect the worker's own log for its last message."
	}
	return parse(stream), []model.Limit{limit}
}
