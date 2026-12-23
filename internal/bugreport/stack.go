package bugreport

import (
	"errors"
	"runtime"
	"slices"
	"strings"
)

// Crash is one panic or fatal error parsed from Go traceback text. Only the
// fixed error class and Marshal function names survive parsing: the panic
// message, file paths, line numbers and arguments are dropped.
type Crash struct {
	ErrorClass string
	Stack      []string
}

// panicClasses maps the start of a Go runtime panic message to its class.
// The order matters: the first match wins.
var panicClasses = []struct{ prefix, class string }{
	{"runtime error: invalid memory address or nil pointer dereference", "runtime.nil_deref"},
	{"runtime error: index out of range", "runtime.index_out_of_range"},
	{"runtime error: slice bounds out of range", "runtime.slice_bounds"},
	{"runtime error: integer divide by zero", "runtime.divide_by_zero"},
	{"runtime error: makeslice", "runtime.makeslice"},
	{"runtime error: hash of unhashable type", "runtime.unhashable"},
	{"runtime error: comparing uncomparable type", "runtime.uncomparable"},
	{"runtime error:", "runtime.other"},
	{"assignment to entry in nil map", "runtime.nil_map_write"},
	{"interface conversion", "runtime.type_assertion"},
	{"send on closed channel", "runtime.send_on_closed_channel"},
	{"close of closed channel", "runtime.close_closed_channel"},
	{"close of nil channel", "runtime.close_nil_channel"},
}

var fatalClasses = []struct{ prefix, class string }{
	{"concurrent map", "fatal.concurrent_map"},
	{"out of memory", "fatal.out_of_memory"},
	{"runtime: out of memory", "fatal.out_of_memory"},
	{"all goroutines are asleep", "fatal.deadlock"},
	{"stack overflow", "fatal.stack_overflow"},
	{"unexpected signal", "fatal.signal"},
	{"fault", "fatal.signal"},
}

// classifyPanicMessage maps a panic message to a fixed class. Text that
// matches no runtime pattern is "panic.value": the message itself is never
// kept, because it can carry paths or user data.
func classifyPanicMessage(message string) string {
	message = strings.TrimSpace(message)
	for _, c := range panicClasses {
		if strings.HasPrefix(message, c.prefix) {
			return c.class
		}
	}
	return "panic.value"
}

func classifyFatalMessage(message string) string {
	message = strings.TrimSpace(message)
	for _, c := range fatalClasses {
		if strings.HasPrefix(message, c.prefix) {
			return c.class
		}
	}
	return "fatal.other"
}

// ClassifyRecovered maps a value recovered from panic to a fixed class. It
// agrees with what the traceback of the same panic classifies to (Go prints
// a string, an error and other values alike), so the record a recover makes
// and the one parsed from stderr share a signature.
func ClassifyRecovered(value any) string {
	var runtimeErr runtime.Error
	if err, ok := value.(error); ok && errors.As(err, &runtimeErr) {
		return classifyPanicMessage(runtimeErr.Error())
	}
	return "panic.value"
}

// reducedCrash accepts the output of ReduceTraceback, rechecking both
// the closed class set and the function names on every read from disk.
func reducedCrash(lines []string) (Crash, bool) {
	header, kind, ok := strings.Cut(lines[0], ": <")
	if !ok || (header != "panic" && header != "fatal error") {
		return Crash{}, false
	}
	class, ok := strings.CutSuffix(kind, ">")
	if !ok {
		return Crash{}, false
	}
	known := class == "panic.value" || class == "fatal.other"
	for _, rules := range [][]struct{ prefix, class string }{panicClasses, fatalClasses} {
		for _, r := range rules {
			known = known || class == r.class
		}
	}
	if !known {
		return Crash{}, false
	}
	var stack []string
	for _, line := range lines[1:] {
		frame, ok := strings.CutPrefix(line, "  ")
		if !ok {
			break
		}
		stack = append(stack, frame)
	}
	return Crash{ErrorClass: class, Stack: FilterStack(stack)}, true
}

// ParseCrashes finds every panic and fatal error in Go traceback text (a
// crash file or a captured stderr) and keeps, for each, its class and the
// Marshal frames of the goroutine that failed.
func ParseCrashes(text string) []Crash {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if reduced, ok := reducedCrash(lines); ok {
		return []Crash{reduced}
	}
	var crashes []Crash
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		var class string
		switch {
		case strings.HasPrefix(line, "panic: "):
			class = classifyPanicMessage(strings.TrimPrefix(line, "panic: "))
		case strings.HasPrefix(line, "fatal error: "):
			class = classifyFatalMessage(strings.TrimPrefix(line, "fatal error: "))
		default:
			continue
		}
		// The trace is the first goroutine block after the header.
		j := i + 1
		for j < len(lines) && !strings.HasPrefix(lines[j], "goroutine ") {
			if strings.HasPrefix(lines[j], "panic: ") || strings.HasPrefix(lines[j], "fatal error: ") {
				break
			}
			j++
		}
		var block []string
		if j < len(lines) && strings.HasPrefix(lines[j], "goroutine ") {
			k := j + 1
			for k < len(lines) && strings.TrimSpace(lines[k]) != "" {
				block = append(block, lines[k])
				k++
			}
			i = k
		}
		crashes = append(crashes, Crash{ErrorClass: class, Stack: StackFromTrace(strings.Join(block, "\n"))})
	}
	if len(crashes) == 0 {
		if crash, ok := crashWithoutHeader(lines); ok {
			return []Crash{crash}
		}
	}
	return crashes
}

// crashWithoutHeader is a fatal error of the Go runtime in a crash file. Go
// writes "fatal error: ..." before it begins to copy its output to that file,
// so the file starts with the stacks and the reason is not in it. A dump that
// somebody asked for with a signal starts with the name of the signal.
func crashWithoutHeader(lines []string) (Crash, bool) {
	first := slices.IndexFunc(lines, func(line string) bool { return strings.TrimSpace(line) != "" })
	if first < 0 || lines[first] != "runtime stack:" && !strings.HasPrefix(lines[first], "goroutine ") {
		return Crash{}, false
	}
	at := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "goroutine ") })
	if at < 0 {
		return Crash{ErrorClass: "fatal.other", Stack: []string{}}, true
	}
	block := lines[at+1:]
	if end := slices.IndexFunc(block, func(line string) bool { return strings.TrimSpace(line) == "" }); end >= 0 {
		block = block[:end]
	}
	crash := Crash{ErrorClass: "fatal.other", Stack: []string{}}
	if strings.Contains(lines[at], "[running") { // else it is not the one that failed
		crash.Stack = StackFromTrace(strings.Join(block, "\n"))
	}
	if slices.ContainsFunc(block, func(line string) bool { return strings.HasPrefix(line, "internal/runtime/maps.fatal(") }) {
		crash.ErrorClass = "fatal.concurrent_map"
	}
	return crash, true
}

// StackFromTrace returns the Marshal function names of one goroutine's
// frames, innermost first. Frames before the last runtime panic frame (the
// recover machinery) are skipped; argument lists, file:line rows and frames
// outside the Marshal module are dropped.
func StackFromTrace(trace string) []string {
	var names []string
	for _, line := range strings.Split(trace, "\n") {
		if line == "" || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "goroutine ") {
			continue
		}
		name := frameName(line)
		if name == "" {
			continue
		}
		if name == "panic" || name == "runtime.gopanic" {
			names = names[:0]
			continue
		}
		names = append(names, name)
	}
	return FilterStack(names)
}

// FilterStack keeps the names the contract allows, in order, up to 40.
func FilterStack(names []string) []string {
	out := []string{}
	for _, name := range names {
		if ValidStackEntry(name) && len(out) < maxStack {
			out = append(out, name)
		}
	}
	return out
}

// frameName extracts the function name from one traceback frame line.
func frameName(line string) string {
	line = strings.TrimSpace(line)
	if rest, ok := strings.CutPrefix(line, "created by "); ok {
		if i := strings.Index(rest, " in goroutine "); i >= 0 {
			rest = rest[:i]
		}
		return rest
	}
	if strings.HasPrefix(line, "...") || strings.HasPrefix(line, "[") {
		return ""
	}
	if strings.HasSuffix(line, ")") {
		if i := strings.LastIndex(line, "("); i > 0 {
			return line[:i]
		}
	}
	return ""
}
