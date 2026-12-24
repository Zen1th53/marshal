package tui

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Marshal's own messages were written for a person who types commands: "Merge it
// with /marshal merge order-1." On the screen, and in what the Marshal is told
// for the owner, such a command stands as the button that does it: "Merge it with
// [Merge order-1]." A click on the button does it (wayWords). The texts keep the
// command inside, because Marshal compares and sorts some of them by it. Texts of
// a model, a worker or a file are never touched.

// way is a button in a text: its words, and the command it stands for. A command
// that lacks something, such as a reason, opens Actions with find typed in it.
type way struct{ label, command, find string }

// wayNames are the plain words of Marshal's commands, the longest name first in
// a match. "%" is the command's argument; without one it is left out.
var wayNames = map[string]string{
	"/marshal":                       "Actions",
	"/marshal accept":                "Accept %",
	"/marshal accept-unreviewed":     "Accept % without a review",
	"/marshal amend":                 "Change the plan",
	"/marshal amend approve":         "Approve the change of the plan",
	"/marshal amend deny":            "Refuse the change of the plan",
	"/marshal approve":               "Approve the plan",
	"/marshal approve-task":          "Approve %",
	"/marshal architecture":          "Architecture of the project",
	"/marshal architecture draft":    "Architecture of the project",
	"/marshal build":                 "Build %",
	"/marshal cancel":                "Cancel %",
	"/marshal chat":                  "Open the Marshal's conversation",
	"/marshal check":                 "Run the final check",
	"/marshal close":                 "Finish the run",
	"/marshal criteria":              "Change %",
	"/marshal deliver":               "Finish the run",
	"/marshal draft discard":         "Discard the draft",
	"/marshal drop":                  "Drop %",
	"/marshal edit":                  "Change %",
	"/marshal files":                 "Change %",
	"/marshal goal":                  "Set the goal",
	"/marshal help":                  "Actions",
	"/marshal instructions":          "Change %",
	"/marshal merge":                 "Merge %",
	"/marshal model":                 changeEngine,
	"/marshal models":                "Show the models",
	"/marshal note":                  "Change %",
	"/marshal plan":                  "Plan the work",
	"/marshal reassign":              "Give % to another worker",
	"/marshal retry":                 "Try % again",
	"/marshal return":                "Return %",
	"/marshal review":                "Review %",
	"/marshal settings":              "Settings",
	"/marshal status":                "Show the run",
	"/marshal stop":                  "Stop %",
	"/marshal tasks":                 "Draft the tasks",
	"/marshal use-plan":              "Use the approved plan",
	"/marshal web":                   webPageTitle,
	"/marshal web copy":              "Copy a link to the Web page",
	"/approvals history":             "Earlier approvals",
	"/backup restore":                "Restore %",
	"/codex sandbox":                 "Open Codex with %",
	"/continue":                      "Continue",
	"/diff":                          "Open the diff",
	"/doctor":                        "Check the setup again",
	"/effort":                        changeEngine,
	"/egress":                        "Network access",
	"/egress allow":                  "Allow network for %",
	"/egress revoke":                 "End network access of %",
	"/end":                           "Close this conversation",
	"/goal":                          "Set the goal",
	"/goal cancel":                   "Cancel the goal",
	"/goal cancel confirm":           "Yes, cancel the goal",
	"/goal edit":                     "Change the goal",
	"/harness verify":                "Check %",
	"/help":                          "Actions",
	"/help all":                      "Actions",
	"/login":                         "Sign in to %",
	"/model":                         changeEngine,
	"/model select":                  changeEngine,
	"/models":                        "Show the models",
	"/permission":                    "Permissions",
	"/permission credential request": "Ask for the sign-in of %",
	"/permission credential status":  "Show the sign-in of %",
	"/permission read allow":         "Allow reading %",
	"/plan":                          "Plan the work",
	"/provider check":                "Check %",
	"/provider status":               "Check the engines",
	"/provider use":                  changeEngine,
	"/quit":                          "Leave this terminal",
	"/report c":                      "Copy the report",
	"/report e":                      "Check the file again",
	"/report f":                      "Keep the file",
	"/report g":                      "Open a GitHub issue",
	"/report":                        "Report a problem",
	"/review":                        "Review the changes",
	"/rollback":                      "Go back to %",
	"/sessions":                      "Conversations",
	"/sessions back":                 "Go back to an earlier message",
	"/sessions copy":                 "Copy the conversation",
	"/sessions earlier":              "Go on with the earlier conversation",
	"/sessions new":                  "Start a new conversation",
	"/status":                        "Show the run",
	"/stop":                          "Stop",
	"/store":                         "Check the saved data",
	"/takeover":                      "Take over %",
	"/task-model":                    "Change the model of %",
	"/update":                        "Check for updates",
	"/update install":                "Install the update",
	"/view board":                    "Open the Board",
	"/view chat closed":              "The other conversation is closed",
	"/view chat new":                 "Start a new conversation",
	"/view chat pending":             "Show the message that was not sent",
	"/view chat resolve":             "Close message %",
	"/view classic":                  "Open the classic transcript",
	"/view console":                  "Open the Console",
}

// wayOpens are the commands that only show something or open a place where the
// owner still chooses: their button acts without a question.
var wayOpens = []string{"/marshal architecture", "/marshal chat", "/marshal help", "/marshal model", "/marshal models", "/marshal settings",
	"/marshal status", "/marshal web", "/approvals", "/diff", "/doctor", "/goal cancel", "/help", "/models", "/permission credential status", "/provider check", "/provider status", "/report",
	"/sessions", "/status", "/store", "/update", "/view"}

// wayOnlyOpens reports a command of wayOpens. The answer to a question, and what
// gives up a message, is never one: a click on it asks first.
func wayOnlyOpens(command string) bool {
	return !strings.Contains(command+" ", " confirm ") && !strings.HasPrefix(command, "/view chat resolve") && command != "/view chat closed" &&
		slices.ContainsFunc(wayOpens, func(open string) bool { return command == open || strings.HasPrefix(command, open+" ") })
}

// wayFind is what is searched in Actions for a command that is not complete.
var wayFind = map[string]string{
	"/marshal build": "build", "/marshal merge": "merge", "/marshal return": "return", "/marshal review": "review", "/marshal retry": "build",
	"/marshal stop": "stop", "/marshal model": "model", "/provider use": "model", "/model": "model", "/model select": "model", "/effort": "model",
}

var (
	// wayCommand is a command in a sentence, with the word that says to type it.
	wayCommand = regexp.MustCompile("(?:\\b(?i:(type|run|use|press|choose))\\s+)?([`\"“]?)(/[a-z?][a-z?-]*)((?: [^\\s\\[\\]`\"“”·|]+)*)")
	wayArg     = regexp.MustCompile(`^(?:<[^<>]*>|\[[^\[\]]*\]|[A-Za-z0-9][A-Za-z0-9._/#@:-]*)(?:\.\.\.)?$`)
	wayPlace   = regexp.MustCompile(` (?:on the (?:MARSHAL )?Board|in (?:this chat|the chat|the terminal))\b`)
	// wayKeyWord is an action the older texts named by its key.
	wayKeyWord = regexp.MustCompile(`(?:(?i:\bchoose) )?Ctrl\+K Continue\b|\b[Pp]ress [aw] on the Board(?: to open (?:Architecture|the Web Board)\b)?`)
)

// wayFirst are the first words of all of Marshal's commands.
var wayFirst = sync.OnceValue(func() map[string]bool {
	first := map[string]bool{"/marshal": true}
	for name := range wayNames {
		word, _, _ := strings.Cut(name, " ")
		first[word] = true
	}
	for _, c := range GlobalRegistry.All() {
		if words := strings.Fields(c.TUISurface); len(words) > 0 && strings.HasPrefix(words[0], "/") {
			first[words[0]] = true
		}
	}
	return first
})

// waySubcommands are the second words of the commands that have no plain name of
// their own.
var waySubcommands = []string{"allow", "apply", "cli", "copy", "create", "credential", "deny", "diff", "exec", "exact", "fork", "history", "inspect", "install",
	"list", "live", "mcp", "network", "new", "open", "promote", "read", "reject", "request", "resolve", "resume", "review", "revoke", "sandbox", "search", "select",
	"skill", "status", "verify", "verify-native", "violations", "write"}

// plainWays puts the buttons in the place of the typed commands of text, which is
// a message of Marshal's own. The lines of a list of commands, and "usage:", are
// answers about commands and stay.
func plainWays(text string) (string, []way) {
	if !strings.Contains(text, "/") && !wayKeyWord.MatchString(text) {
		return text, nil
	}
	var ways []way
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		bare := strings.TrimSpace(line)
		if strings.HasPrefix(bare, "/") && strings.Contains(bare, "  ") || strings.HasPrefix(strings.ToLower(bare), "usage") {
			continue
		}
		line = wayKeyWord.ReplaceAllStringFunc(line, func(key string) string {
			w := way{label: "Continue", command: "/continue"}
			if strings.HasPrefix(key[1:], "ress a ") {
				w = way{label: wayNames["/marshal architecture"], command: "/marshal architecture"}
			} else if strings.HasPrefix(key[1:], "ress w ") {
				w = way{label: webPageTitle, command: "/marshal web"}
			}
			ways = append(ways, w)
			if key[0] == 'P' {
				return "Choose [" + w.label + "]"
			}
			return "choose [" + w.label + "]"
		})
		if strings.Contains(line, "/") {
			line, ways = plainLine(line, ways)
		}
		if strings.HasPrefix(line, "choose [") {
			line = "C" + line[1:]
		}
		lines[i] = strings.ReplaceAll(line, ". choose [", ". Choose [")
	}
	return strings.Join(lines, "\n"), ways
}

func plainLine(line string, ways []way) (string, []way) {
	var out strings.Builder
	found := len(ways)
	for line != "" {
		at := wayCommand.FindStringSubmatchIndex(line)
		if at == nil {
			break
		}
		start := at[0]
		name, rest := line[at[6]:at[7]], strings.Fields(line[at[8]:at[9]])
		if !wayFirst()[name] || strings.HasPrefix(line[at[7]:], "/") || !saysCommand(out.String()+line[:at[6]], name, line[at[7]:], len(ways) > found) {
			out.WriteString(line[:at[7]])
			line = line[at[7]:]
			continue
		}
		w, used := wayOf(name, rest)
		end := at[7]
		for range used {
			end += 1 + strings.IndexFunc(line[end+1:]+" ", func(r rune) bool { return r == ' ' })
		}
		// What ends the sentence is no part of the command.
		for end > at[7] && strings.ContainsRune(".,;:)", rune(line[end-1])) {
			end--
		}
		tail := line[end:]
		if at[4] != at[5] {
			tail = strings.TrimLeft(tail, "`\"”")
		}
		if place := wayPlace.FindStringIndex(tail); place != nil && place[0] == 0 {
			tail = tail[place[1]:]
		}
		head := line[:start]
		if at[2] >= 0 {
			verb := "choose "
			if first := line[at[2]]; first >= 'A' && first <= 'Z' {
				verb = "Choose "
			}
			head += verb
		}
		out.WriteString(head + "[" + w.label + "]")
		ways = append(ways, w)
		line = tail
	}
	out.WriteString(line)
	return out.String(), ways
}

// saysCommand reports whether name, between before and after, is said as a command
// of Marshal's. The owner's own work has such words too: "Add the /login page" and
// "GET /status" are no commands. Only /marshal needs no more than its name. earlier
// says that a command stands before it in the line.
func saysCommand(before, name, after string, earlier bool) bool {
	bare := strings.TrimRight(before, "`\"“(")
	if bare != "" && bare == before && !strings.ContainsRune(" :'", rune(before[len(before)-1])) {
		return false // part of a path
	}
	if name == "/marshal" {
		return true
	}
	next := strings.FieldsFunc(after, func(r rune) bool { return !unicode.IsLetter(r) })
	if len(next) > 0 && strings.HasPrefix(after, " "+next[0]) && oneOf(strings.ToLower(next[0]), "api", "button", "endpoint", "endpoints", "form", "handler", "link", "page", "pages",
		"path", "route", "routes", "screen", "url", "view") {
		return false
	}
	words := strings.Fields(bare)
	if len(words) == 0 {
		return true
	}
	last := strings.ToLower(words[len(words)-1])
	if oneOf(last, "and", "or", "then") || strings.HasSuffix(last, ",") {
		return earlier || last == "or" && len(words) > 1 && strings.HasSuffix(words[len(words)-2], ",") // "Keep waiting, or /stop"
	}
	return strings.ContainsRune(":;.?·|→", []rune(last)[len([]rune(last))-1]) ||
		oneOf(last, "check", "choose", "follow", "in", "inspect", "press", "requires", "retry", "run", "see", "try", "type", "use", "with")
}

// wayOf names the command name with the words after it, and says how many of
// them belong to it.
func wayOf(name string, rest []string) (way, int) {
	clean := func(word string) string { return strings.TrimRight(word, ".,;:)") }
	key, used := name, 0
	for used < len(rest) {
		longer := key + " " + clean(rest[used])
		if !slices.ContainsFunc(wayKeys(), func(k string) bool { return k == longer || strings.HasPrefix(k, longer+" ") }) {
			break
		}
		key, used = longer, used+1
		if clean(rest[used-1]) != rest[used-1] {
			break
		}
	}
	for used > 0 && wayNames[key] == "" {
		key, used = key[:strings.LastIndex(key, " ")], used-1
	}
	ended := used > 0 && clean(rest[used-1]) != rest[used-1]
	label, named := wayNames[key]
	command, missing, sure, arg := key, false, false, ""
	for !ended && used < len(rest) {
		word := clean(rest[used])
		ended = word != rest[used]
		if !wayArg.MatchString(word) && !strings.HasPrefix(word, "--") {
			break
		}
		if word == "confirm" {
			// The answer to a question: what comes after it is only a mark.
			command, used, sure = command+" confirm", used+1, true
			continue
		}
		if key == "/marshal edit" && arg != "" && word == "check" {
			used, missing = used+1, true
			continue
		}
		placeholder := strings.HasPrefix(word, "<") || strings.HasPrefix(word, "[")
		id := strings.ContainsAny(word, "0123456789-_.") || !named && slices.Contains(waySubcommands, word) || len(word) == 1 && word != "a" ||
			wayValue(key, word) && arg == "" || key == "/marshal settings" && arg != "" && oneOf(word, "on", "off", "on|off")
		if !placeholder && !id {
			break
		}
		used++
		if placeholder {
			missing = true
			continue
		}
		command += " " + word
		if sure {
			continue
		}
		if arg == "" || !named || oneOf(key, "/marshal settings", "/egress allow", "/egress revoke") {
			if run, task, ok := strings.Cut(word, "/"); ok && strings.HasPrefix(run, "RUN-") {
				word = task // the command keeps the run, the owner knows the task
			}
			arg = strings.TrimSpace(arg + " " + word)
		}
	}
	switch {
	case key == "/marshal settings":
		if arg != "" {
			label += ": " + strings.ReplaceAll(arg, "-", " ")
		}
		command = key // a setting is chosen in its list
	case !named:
		label = strings.TrimSpace(upperFirst(strings.TrimPrefix(key, "/")) + " " + arg)
	case strings.Contains(label, "%"):
		missing = missing || arg == ""
		label = strings.Join(strings.Fields(strings.ReplaceAll(label, "%", arg)), " ")
	}
	if sure {
		label = "Yes, " + strings.ToLower(label[:1]) + label[1:]
	}
	w := way{label: label, command: command}
	if missing || oneOf(key, "/goal", "/goal edit", "/marshal amend", "/marshal return", "/provider use", "/model", "/model select", "/effort") {
		w.command, w.find = "", wayFind[key]
	}
	return w, used
}

// wayValue reports a plain word that is the argument of key: the name of an
// engine or of a setting.
func wayValue(key, word string) bool {
	switch key {
	case "/provider check", "/provider use", "/harness verify", "/login", "/marshal model", "/model select", "/models", "/takeover":
		return oneOf(word, "claude", "codex", "agy", "opencode", "antigravity")
	case "/marshal settings":
		return oneOf(word, "notifications", "telemetry", "parallel")
	}
	return false
}

var wayKeys = sync.OnceValue(func() []string {
	keys := make([]string, 0, len(wayNames))
	for k := range wayNames {
		keys = append(keys, k)
	}
	return keys
})

// sayPlain is plainWays for a line that is painted now. The words of a button are
// kept together until the line is wrapped (ungluedRows).
func (w *Workspace) sayPlain(text string) string {
	text, ways := plainWays(text)
	w.offerWays(ways)
	return gluedWays(text, ways)
}

func gluedWays(text string, ways []way) string {
	for _, now := range ways {
		word := "[" + now.label + "]"
		text = strings.ReplaceAll(text, word, strings.ReplaceAll(word, " ", homeGlue))
	}
	return text
}

// offerWays makes the buttons of a text that is painted now take clicks.
func (w *Workspace) offerWays(ways []way) {
	for _, now := range ways {
		if !slices.Contains(w.boardUI.ways, now) {
			w.boardUI.ways = append(w.boardUI.ways, now)
		}
	}
}

func ungluedRows(lines []string) []string {
	for i, line := range lines {
		if strings.Contains(line, homeGlue) {
			lines[i] = strings.ReplaceAll(line, homeGlue, " ")
		}
	}
	return lines
}

// plainBody is the Board as its summary is drawn, with buttons in the sentences.
func (c *consoleStatus) plainBody(b vm.Board) vm.Board {
	w := c.attention.w
	if w == nil {
		return b
	}
	n := &b.NowLine
	n.Work, n.Marshal, n.FromYou = w.sayPlain(n.Work), w.sayPlain(n.Marshal), w.sayPlain(n.FromYou)
	return b
}

// wayWords are the places of the buttons that stand in Marshal's messages.
func (w *Workspace) wayWords() []clickWord {
	var words []clickWord
	for _, now := range w.boardUI.ways {
		if slices.ContainsFunc(w.boardUI.ways, func(o way) bool { return o.label == now.label && o.command != now.command }) {
			// Tasks of two runs can have one name: the owner chooses in Actions.
			now.command, now.find = "", strings.ToLower(now.label)
		}
		words = append(words, clickWord{text: "[" + now.label + "]", id: "way:" + now.label, to: func(ctx context.Context, _ KeyEvent) { clickCall.way(w, ctx, now) }})
	}
	return words
}

// pressWay does what a button in a message says. A step of one task and what only
// opens something act at once, all else asks first.
func (w *Workspace) pressWay(ctx context.Context, now way) {
	switch {
	case now.label == changeEngine:
		w.openMarshalPicker(ctx)
	case now.label == "Actions" || now.command == "":
		w.palette.Open()
		for _, r := range now.find {
			w.palette.HandleKey(KeyEvent{Type: KeyRune, Rune: r, Burst: true})
		}
		if now.find == "" && now.label != "Actions" {
			w.palette.Close()
			w.setOutput("Tell the Marshal in your own words what you want; it does the rest.", false)
		}
	case strings.HasPrefix(now.command, "/marshal build ") || strings.HasPrefix(now.command, "/marshal merge ") || strings.HasPrefix(now.command, "/marshal review ") ||
		wayOnlyOpens(now.command):
		w.runCommand(ctx, now.command)
	case now.command == "/quit":
		w.requestQuit(ctx)
	case now.command == "/stop":
		w.askPaletteStop(KeyEvent{Type: KeyMouse}, PaletteAction{ID: "workers.stop", Command: "/stop"})
	default:
		label := []rune(now.label)
		step := strings.ToLower(string(label[:1])) + string(label[1:])
		w.paletteStop = paletteStop{command: now.command, prompt: keyStepAsk(step), arm: w.armKey(KeyEvent{Type: KeyMouse}), step: step}
		w.setOutput(w.paletteStop.prompt, false)
	}
}

// plainCard puts buttons in the sentences of a card, and returns them.
func plainCard(c *vm.Decision) []way {
	var ways []way
	for _, text := range cardTexts(c) {
		plain, more := plainWays(*text)
		*text, ways = plain, append(ways, more...)
	}
	return ways
}

func cardTexts(c *vm.Decision) []*string {
	texts := []*string{&c.Title, &c.Summary, &c.ChangedNote}
	for i := range c.Lines {
		texts = append(texts, &c.Lines[i].Text, &c.Lines[i].Note)
	}
	return texts
}

// toldWays is plainWays for what the Marshal is told: it passes it on to the owner.
// Only lines with a command of the work change, because such a text can quote others.
func toldWays(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.Contains(line, "/marshal") {
			lines[i], _ = plainWays(line)
		}
	}
	return strings.Join(lines, "\n")
}

// answersAboutCommands reports a command whose answer is a list of commands or
// the text of a file, which stays as it is.
func answersAboutCommands(command string) bool {
	name, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	return oneOf(name, "/help", "/?", "/memory", "/inspect", "/evidence", "/diff", "/logs", "/takeover")
}
