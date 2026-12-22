package marshal

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// rootScan is what a command line says about commands as root. It reads the line
// as a shell does: words with their quotes removed, the commands inside
// substitutions, and the text that another program or a shell is given to run.
type rootScan struct {
	wraps func(string) bool

	hit     bool // a command as root is started
	named   bool // a root program is a word somewhere, also as mere text
	runtime bool // a program's name is only known when the line runs
	fed     bool // a shell runs text that it is given on its input
	other   bool // something else than the harmless textPrograms is started
	broken  bool // a quote or a bracket is never closed

	texts []string // the quoted words and here-documents of the line

	left *int // how much text may still be read, as nested texts are read again
}

func newRootScan(command string, wraps func(string) bool) rootScan {
	left := 1<<16 + 8*len(command)
	return rootScan{wraps: wraps, left: &left}
}

// maxShellDepth is far more nesting than a real command has. A deeper one is
// refused.
const maxShellDepth = 64

var (
	// shellKeywords stand before a command, or close one.
	shellKeywords = wordSet("if then elif else fi while until do done esac ! coproc begin and or not")

	// rootWrappers run another command, or code, given in their arguments.
	rootWrappers = wordSet(`sh bash zsh fish dash ksh csh tcsh ash env xargs eval exec nohup time command builtin nice ionice
		timeout watch setsid stdbuf busybox toybox find fd parallel chroot nsenter unshare ssh sshpass docker podman kubectl
		flock script strace ltrace awk gawk mawk source . caffeinate arch trap alias noglob nocorrect repeat chrt taskset
		systemd-run setpriv unbuffer expect tmux screen at batch gtimeout gxargs genv gnice gfind gtime entr xvfb-run nix-shell`)

	// shellPrograms run the text on their input.
	shellPrograms = wordSet("sh bash zsh fish dash ksh csh tcsh ash source . ssh parallel at batch")

	commandShells = wordSet("sh bash zsh dash ksh ash")
	shellOption   = regexp.MustCompile(`^-[a-z]+$`)

	// textPrograms start nothing that their arguments say. A line of only these
	// can hold any text.
	textPrograms = wordSet("echo printf grep egrep fgrep rg cat head tail uniq wc cut ls cd true false test [ [[ : for case select function")
	textGit      = wordSet("commit add status log diff show grep")

	shellAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[^\]]*\])?\+?=`)
	shellLookup     = regexp.MustCompile(`^-p?[vV]`)
	shellFD         = regexp.MustCompile(`^([0-9]+|\{\w+\})$`)
	shellNumber     = regexp.MustCompile(`^[0-9.]+[a-z]?$`)
)

// runsRoot is the verdict on everything that was read.
func (s *rootScan) runsRoot() bool {
	if s.hit || s.named && (s.runtime || s.fed) {
		return true
	}
	return s.fed && slices.ContainsFunc(s.texts, func(text string) bool {
		inside := rootScan{wraps: s.wraps, left: s.left}
		inside.script(text, false, 0)
		return inside.runsRoot()
	})
}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

func programName(word string) string { return strings.ToLower(path.Base(word)) }

func (s *rootScan) wrapper(name string) bool {
	return rootWrappers[name] || s.wraps != nil && s.wraps(name)
}

// namesRoot reports a root program as a whole word of a text, alone or at the end
// of a path: S=/usr/bin/sudo has one, sudo.txt and sudoers have none.
func namesRoot(text string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r > 127 || strings.ContainsRune("_./+-", r))
	}), func(word string) bool { return slices.Contains(rootCommandNames, programName(word)) })
}

// shellWord is one word. Expansions stay in text as they are written.
type shellWord struct {
	text    string
	fixed   string // text without its expansions
	quoted  bool
	runtime bool // it has an expansion
	pattern bool // it has a * ? or [ that the shell expands
	braces  bool // it has a { that the shell may expand

	textBytes, fixedBytes []byte // while it is read
}

func (w *shellWord) add(c ...byte) {
	w.textBytes = append(w.textBytes, c...)
	w.fixedBytes = append(w.fixedBytes, c...)
}

func (w *shellWord) expand(text string) {
	w.textBytes = append(w.textBytes, text...)
	w.runtime = true
}

func (w *shellWord) done() shellWord {
	w.text, w.fixed = string(w.textBytes), string(w.fixedBytes)
	w.runtime = w.runtime || w.braces && strings.ContainsAny(w.fixed, ",.")
	return *w
}

// command looks at one command. piped: it reads what the one before it writes.
// given: it has a text of the line as its input.
func (s *rootScan) command(words []shellWord, piped, given bool, depth int) {
	for len(words) > 0 && (shellKeywords[words[0].text] || shellAssignment.MatchString(words[0].text)) {
		words = words[1:]
	}
	if len(words) == 0 {
		return
	}
	program, args := words[0], words[1:]
	program.fixed = strings.TrimPrefix(program.fixed, "=") // zsh: the path of a program
	name := programName(program.fixed)
	if program.runtime {
		s.runtime, s.other = true, true
	}
	if slices.ContainsFunc(rootCommandNames, func(root string) bool {
		if name == root {
			return true
		}
		// Without a folder a pattern stands for a file of the current one.
		fits, err := path.Match(name, root)
		return program.pattern && strings.Contains(program.fixed, "/") && err == nil && fits
	}) {
		s.hit = true
		return
	}
	switch {
	case name == "command" && len(args) > 0 && shellLookup.MatchString(args[0].text):
		return // it only looks the name up
	case s.wrapper(name):
		s.other = true
		s.wrapped(name, args, piped, given, depth)
	case textPrograms[name], name == "git" && len(args) > 0 && textGit[args[0].text]:
	default:
		s.other = true
	}
}

// wrapped looks at the arguments of a program that runs what they say. Which of
// them is the command differs from program to program, so each one counts.
func (s *rootScan) wrapped(name string, args []shellWord, piped, given bool, depth int) {
	shell, inner, wrappers := shellPrograms[name], false, false
	option := false
	for _, arg := range args {
		if namesRoot(arg.text) || namesRoot(arg.fixed) {
			s.hit = true
			return
		}
		shell = shell || shellPrograms[programName(arg.text)]
		if strings.ContainsAny(arg.text, " \t\n;|&<>(){}'\"\\$`") && !strings.HasSuffix(name, "awk") {
			s.script(arg.text, false, depth+1)
		}
		if inner {
			continue
		}
		switch {
		case strings.HasPrefix(arg.text, "-"):
			option = true
			continue
		case arg.runtime && !shellAssignment.MatchString(arg.text):
			s.runtime = true
		case shellNumber.MatchString(arg.text), shellAssignment.MatchString(arg.text):
		case s.wrapper(programName(arg.text)):
			wrappers = true
		case !option: // after an option it can be the option's value
			inner = true
		}
		option = false
	}
	if (piped || given) && (shell || strings.HasSuffix(name, "xargs") && wrappers && !inner) {
		s.fed = true
	}
}

// script reads a whole text as commands. piped: its first command has an input.
func (s *rootScan) script(text string, piped bool, depth int) {
	if *s.left -= len(text); *s.left < 0 || depth > maxShellDepth {
		s.hit = true
		return
	}
	r := shellReader{scan: s, src: text, depth: depth}
	for r.pos < len(r.src) && !s.hit {
		r.commands(0, piped)
	}
	if len(r.bodies) > 0 {
		s.broken = true
	}
}

// shellScript is the script of a line that is nothing but a shell with a quoted
// one: Codex sends every command as /bin/zsh -lc '…'.
func shellScript(command string) (string, bool) {
	scan := newRootScan(command, nil)
	r := shellReader{scan: &scan, src: command}
	var words []shellWord
	for r.pos < len(r.src) {
		if r.at(0) == ' ' {
			r.pos++
			continue
		}
		start := r.pos
		w := r.word()
		if r.pos == start || w.runtime || scan.hit || scan.broken {
			return "", false
		}
		words = append(words, w)
	}
	last := len(words) - 1
	if last < 2 || !words[last].quoted || !strings.HasSuffix(words[last-1].text, "c") || !commandShells[programName(words[0].text)] ||
		slices.ContainsFunc(words[1:last], func(w shellWord) bool { return !shellOption.MatchString(w.text) }) {
		return "", false
	}
	return words[last].text, true
}

type shellBody struct {
	end          string
	tabs, quoted bool
}

type shellReader struct {
	scan   *rootScan
	src    string
	pos    int
	depth  int
	sums   bool        // inside (( )), where << is no here-document
	bodies []shellBody // here-documents that start after this line
}

func (r *shellReader) at(offset int) byte {
	if r.pos+offset < len(r.src) {
		return r.src[r.pos+offset]
	}
	return 0
}

// enter guards the recursion. A line that is nested too deep is refused.
func (r *shellReader) enter() (leave func(), ok bool) {
	if r.depth >= maxShellDepth {
		r.scan.hit, r.pos = true, len(r.src)
		return nil, false
	}
	r.depth++
	return func() { r.depth-- }, true
}

// commands reads commands up to end, or the end of the text.
func (r *shellReader) commands(end byte, piped bool) {
	leave, ok := r.enter()
	if !ok {
		return
	}
	defer leave()
	var words []shellWord
	given, cases := false, 0
	// open counts the cases in which a ) ends a pattern, with the words so far.
	open := func() int {
		first := slices.IndexFunc(words, func(w shellWord) bool { return !shellKeywords[w.text] || w.text == "esac" })
		switch {
		case first >= 0 && words[first].text == "case":
			return cases + 1
		case first >= 0 && words[first].text == "esac":
			return cases - 1
		}
		return cases
	}
	finish := func(pipe bool) {
		cases = open()
		r.scan.command(words, piped, given, r.depth)
		words, given, piped = nil, false, pipe
	}
	for r.pos < len(r.src) && !r.scan.hit {
		c := r.at(0)
		switch {
		case c == ' ' || c == '\t':
			r.pos++
		case c == '\\' && r.at(1) == '\n':
			r.pos += 2
		case c == '\n' || c == '\r':
			finish(piped && len(words) == 0)
			r.pos++
			if c == '\n' {
				r.readBodies()
			}
		case c == '#':
			for r.pos < len(r.src) && r.at(0) != '\n' {
				r.pos++
			}
		case c == ')' && end == ')' && open() <= 0:
			finish(false)
			r.pos++
			return
		case c == ';' || c == ')' || c == '&' && r.at(1) != '>':
			finish(false)
			r.pos++
		case c == '|':
			or := r.at(1) == '|'
			finish(!or)
			r.pos++
			if or || r.at(0) == '&' {
				r.pos++
			}
		case c == '(':
			from := piped && len(words) == 0
			finish(false)
			r.pos++
			sums := r.sums
			r.sums = sums || r.at(0) == '('
			r.commands(')', from)
			r.sums = sums
		case (c == '<' || c == '>') && r.at(1) != '(' || c == '&':
			given = r.redirection() || given
		default:
			w := r.word()
			if c := r.at(0); (c == '<' || c == '>') && !w.quoted && shellFD.MatchString(w.text) {
				continue // the number of a redirection
			}
			if !w.quoted && (w.text == "{" || w.text == "}") {
				finish(piped && len(words) == 0)
				continue
			}
			r.note(w)
			words = append(words, w)
		}
	}
	finish(false)
	if end != 0 {
		r.scan.broken = true
	}
}

func (r *shellReader) note(w shellWord) {
	r.scan.named = r.scan.named || namesRoot(w.text) || namesRoot(w.fixed)
	if w.quoted {
		r.scan.texts = append(r.scan.texts, w.text)
	}
}

// redirection reads one with its target. given: it is a text of the line.
func (r *shellReader) redirection() (given bool) {
	rest := r.src[r.pos:]
	switch {
	case strings.HasPrefix(rest, "<<<"):
		r.pos += 3
		r.note(r.target())
		return true
	case strings.HasPrefix(rest, "<<") && !r.sums:
		r.pos += 2
		body := shellBody{tabs: r.at(0) == '-'}
		if body.tabs {
			r.pos++
		}
		w := r.target()
		body.end, body.quoted = w.text, w.quoted
		r.bodies = append(r.bodies, body)
		return true
	}
	for r.pos++; strings.IndexByte("<>&|", r.at(0)) >= 0 && r.at(1) != '('; {
		r.pos++
	}
	r.note(r.target())
	return false
}

func (r *shellReader) target() shellWord {
	for r.at(0) == ' ' || r.at(0) == '\t' || r.at(0) == '\\' && r.at(1) == '\n' {
		if r.at(0) == '\\' {
			r.pos++
		}
		r.pos++
	}
	return r.word()
}

// readBodies reads the here-documents of the line that ended.
func (r *shellReader) readBodies() {
	bodies := r.bodies
	r.bodies = nil
	for _, body := range bodies {
		start, stop, found := r.pos, len(r.src), false
		for r.pos < len(r.src) && !found {
			line, _, _ := strings.Cut(r.src[r.pos:], "\n")
			stop = r.pos
			r.pos = min(r.pos+len(line)+1, len(r.src))
			line = strings.TrimSuffix(line, "\r")
			if body.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			found = line == body.end
		}
		if !found {
			stop, r.scan.broken = len(r.src), true
		}
		text := r.src[start:stop]
		// To most programs it is data. It counts when a shell reads it.
		r.scan.named = r.scan.named || namesRoot(text)
		r.scan.texts = append(r.scan.texts, text)
		if !body.quoted {
			var w shellWord
			part := shellReader{scan: r.scan, src: text, depth: r.depth}
			part.quoted(&w, 0)
		}
	}
}

// word reads one word. It always moves on, unless it stands before one of the
// characters that end a word.
func (r *shellReader) word() shellWord {
	var w shellWord
	for r.pos < len(r.src) && !r.scan.hit {
		c := r.at(0)
		switch {
		case strings.IndexByte(" \t\r\n;|&()", c) >= 0:
			return w.done()
		case c == '<' || c == '>':
			if r.at(1) != '(' {
				return w.done()
			}
			start := r.pos
			r.pos += 2
			r.commands(')', c == '>')
			w.expand(r.src[start:r.pos])
		case c == '\\':
			r.pos++
			if r.at(0) != '\n' && r.pos < len(r.src) {
				w.add(r.at(0))
				w.quoted = true
			}
			r.pos = min(r.pos+1, len(r.src))
		case c == '\'':
			w.quoted = true
			r.pos++
			text, _, closed := strings.Cut(r.src[r.pos:], "'")
			w.add([]byte(text)...)
			r.pos += len(text) + 1
			r.closed(closed)
		case c == '"':
			r.pos++
			r.quoted(&w, '"')
		case c == '$' && r.at(1) == '\'':
			r.pos += 2
			r.escaped(&w)
		case c == '$' && r.at(1) == '"':
			r.pos += 2
			r.quoted(&w, '"')
		case c == '$' || c == '`':
			r.expansion(&w)
		default:
			w.pattern = w.pattern || c == '*' || c == '?' || c == '['
			w.braces = w.braces || c == '{'
			w.add(c)
			r.pos++
		}
	}
	return w.done()
}

func (r *shellReader) closed(ok bool) {
	if !ok {
		r.scan.broken = true
		r.pos = len(r.src)
	}
}

// quoted reads a text in double quotes, whose expansions run.
func (r *shellReader) quoted(w *shellWord, end byte) {
	w.quoted = true
	for r.pos < len(r.src) && !r.scan.hit {
		c := r.at(0)
		switch {
		case c == end && end != 0:
			r.pos++
			return
		case c == '\\' && r.pos+1 < len(r.src):
			if next := r.at(1); next != '\n' {
				if strings.IndexByte("$`\"\\", next) < 0 {
					w.add('\\')
				}
				w.add(next)
			}
			r.pos += 2
		case c == '$' || c == '`':
			r.expansion(w)
		default:
			w.add(c)
			r.pos++
		}
	}
	r.closed(end == 0 || r.scan.hit)
}

// expansion reads what starts with a $ or a backtick.
func (r *shellReader) expansion(w *shellWord) {
	start := r.pos
	if r.at(0) == '`' {
		var inner strings.Builder
		for r.pos++; r.pos < len(r.src) && r.at(0) != '`'; r.pos++ {
			if r.at(0) == '\\' && strings.IndexByte("`\\$", r.at(1)) >= 0 && r.pos+1 < len(r.src) {
				r.pos++
			}
			inner.WriteByte(r.at(0))
		}
		r.closed(r.pos < len(r.src))
		r.pos = min(r.pos+1, len(r.src))
		r.scan.script(inner.String(), false, r.depth+1)
		w.expand(r.src[start:r.pos])
		return
	}
	r.pos++
	c := r.at(0)
	name := func(c byte) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	switch {
	case c == '(':
		r.pos++
		sums := r.sums
		r.sums = r.at(0) == '('
		r.commands(')', false)
		r.sums = sums
	case c == '{':
		r.pos++
		r.braces()
	case name(c):
		for name(r.at(0)) {
			r.pos++
		}
	case c != 0 && strings.IndexByte("@*#?-$!", c) >= 0:
		r.pos++
	default:
		w.add('$')
		return
	}
	w.expand(r.src[start:r.pos])
}

// braces reads the rest of ${…}. A single quote in it can be a plain character,
// so it hides nothing here.
func (r *shellReader) braces() {
	leave, ok := r.enter()
	if !ok {
		return
	}
	defer leave()
	var inner shellWord
	for r.pos < len(r.src) && !r.scan.hit {
		switch c := r.at(0); c {
		case '}':
			r.pos++
			r.note(inner.done())
			return
		case '\\':
			r.pos = min(r.pos+2, len(r.src))
		case '"':
			r.pos++
			r.quoted(&inner, '"')
		case '$', '`':
			r.expansion(&inner)
		default:
			inner.add(c)
			r.pos++
		}
	}
	r.closed(r.scan.hit)
}

// escaped reads the rest of $'…', where \x73 is a letter.
func (r *shellReader) escaped(w *shellWord) {
	w.quoted = true
	for r.pos < len(r.src) {
		c := r.at(0)
		r.pos++
		if c == '\'' {
			return
		}
		if c != '\\' || r.pos == len(r.src) {
			w.add(c)
			continue
		}
		c = r.at(0)
		digits, base, most := "", 16, 0
		switch {
		case c == 'x':
			most = 2
		case c == 'u':
			most = 4
		case c == 'U':
			most = 8
		case c >= '0' && c <= '7':
			base, most = 8, 3
			r.pos-- // the digit is part of the number
		}
		r.pos++
		if most == 0 {
			w.add(c)
			continue
		}
		for len(digits) < most {
			if _, err := strconv.ParseUint(string([]byte{r.at(0)}), base, 8); err != nil {
				break
			}
			digits += string([]byte{r.at(0)})
			r.pos++
		}
		if value, err := strconv.ParseUint(digits, base, 32); err == nil {
			w.add([]byte(string(rune(value)))...)
		}
	}
	r.closed(false)
}
