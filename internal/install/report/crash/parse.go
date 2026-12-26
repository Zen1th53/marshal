package crash

import (
	"regexp"
	"strings"
)

// maxStack is how many functions a report may hold.
const maxStack = 40

// ownFunction is the name of one of Marshal's own functions.
var ownFunction = regexp.MustCompile(`^github\.com/Zen1th53/marshal/[A-Za-z0-9_./*()\[\]-]{1,160}$`)

type class struct{ begins, name string }

var panicClasses = []class{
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
	{"", "panic.value"},
}

var fatalClasses = []class{
	{"concurrent map", "fatal.concurrent_map"},
	{"out of memory", "fatal.out_of_memory"},
	{"runtime: out of memory", "fatal.out_of_memory"},
	{"all goroutines are asleep", "fatal.deadlock"},
	{"stack overflow", "fatal.stack_overflow"},
	{"unexpected signal", "fatal.signal"},
	{"fault", "fatal.signal"},
	{"", "fatal.other"},
}

func classOf(message string, classes []class) string {
	for _, c := range classes {
		if strings.HasPrefix(message, c.begins) {
			return c.name
		}
	}
	return ""
}

// parse reads the first crash in the trace that Go writes. The message of the
// panic, paths, line numbers and arguments are left out here and go no further.
func parse(trace string) (className string, stack []string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(trace, "\r\n", "\n"), "\n")
	stack = []string{}
	begun := false
	for i, line := range lines {
		first := !begun && line != ""
		begun = begun || first
		if message, is := strings.CutPrefix(line, "panic: "); is {
			className = classOf(message, panicClasses)
		} else if message, is := strings.CutPrefix(line, "fatal error: "); is {
			className = classOf(message, fatalClasses)
		} else if first && (strings.HasPrefix(line, "goroutine ") || line == "runtime stack:") {
			// Go can write the reason of a fatal error only to the screen. Then
			// the kept trace begins with the stacks. Stacks that somebody asked
			// for begin with the name of a signal and are no crash.
			className = "fatal.other"
			if strings.Contains(trace, "\ninternal/runtime/maps.fatal(") {
				className = "fatal.concurrent_map"
			}
		} else {
			continue
		}
		lines = lines[i:]
		break
	}
	if className == "" {
		return "", nil, false
	}
	// The goroutine that failed is the first one, unless all are asleep.
	for i, line := range lines {
		if !strings.HasPrefix(line, "goroutine ") {
			continue
		}
		if strings.Contains(line, "[running") {
			stack = ownStack(lines[i+1:])
		}
		break
	}
	return className, stack, true
}

// ownStack returns Marshal's own functions of one goroutine, the innermost
// first.
func ownStack(lines []string) []string {
	stack := []string{}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			break
		}
		name := functionOf(line)
		if name == "panic" || name == "runtime.gopanic" {
			stack = stack[:0] // what is above only handles the panic
			continue
		}
		if ownFunction.MatchString(name) && len(stack) < maxStack {
			stack = append(stack, name)
		}
	}
	return stack
}

func functionOf(line string) string {
	if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ") {
		return "" // a file and a line number
	}
	if rest, ok := strings.CutPrefix(line, "created by "); ok {
		name, _, _ := strings.Cut(rest, " in goroutine ")
		return name
	}
	if i := strings.LastIndex(line, "("); i > 0 && strings.HasSuffix(line, ")") {
		return line[:i]
	}
	return ""
}
