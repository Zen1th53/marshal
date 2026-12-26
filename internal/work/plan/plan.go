package plan

import (
	"regexp"
	"strings"
)

// Task is one piece of work for one worker.
type Task struct {
	Head  string
	Title string
	Do    string // what is to be done
	Done  string // how one sees that it is done
}

// Brief is what the engine is told for an order. language is a sentence that says in
// which language it writes.
func Brief(order, language string, held bool, rule string) string {
	format := `Write a task exactly like this. The three words Task, Do and Done stay as they are here, at the start of a line; Marshal reads them. Everything after them is in the language of the user's order:

Task: a short title
`
	if held {
		format = rule + "\n" + `Find each place with tree_find and read its card, if it has one. Give each task exactly one head. Split changes to separate heads into separate tasks. Leave parent cards, entry wiring, manifests and lockfiles outside that head to the joiner.
Write a task exactly like this. The four words Task, Head, Do and Done stay as they are here, at the start of a line; Marshal reads them. Keep the address unchanged. Write the rest in the language of the user's order.

Task: a short title
Head: one slash address from the tree, or . for the root
`
	}
	return `You plan work. ` + language + `
The user's order stands at the end of this message. Name files relative to the project's folder, and use no Markdown.
Read the project as far as you need and change nothing: no file, no commit.
Split the order below into a short list of tasks. Each task goes to a different worker, who sees only its own task and starts from the project's last commit, without the work of the others. So make the tasks independent. One task is a good list when the work belongs together.
` + format + `Do: what is to be done, with the places in the project that matter
Done: how one sees that it is done

Write nothing after the last task.

The user's order:

` + order + `

(End of the order.)`
}

// label finds the start of a part, also when an engine decorates it.
var label = regexp.MustCompile(`^\s*#*\s*(?:\d+[.)]\s*)?(?:\*\*)?(Task|Head|Do|Done)(?: \d+)?(?:\*\*)?\s*:(?:\*\*)?\s*(.*)$`)

// Read finds the tasks in a text. before is what stands before the first one.
func Read(text string) (before string, tasks []Task) {
	into := &before
	var part strings.Builder
	flush := func() { *into += part.String(); part.Reset() }
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, "\\"); ok && quoted(rest) && len(tasks) > 0 {
			part.WriteString(rest)
			part.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "```") && (len(tasks) == 0 || strings.TrimSpace(part.String()) == "") {
			continue // a fence around the list
		}
		found := label.FindStringSubmatch(line)
		if found == nil || (found[1] != "Task" && len(tasks) == 0) {
			part.WriteString(line)
			part.WriteByte('\n')
			continue
		}
		flush()
		if found[1] == "Task" {
			tasks = append(tasks, Task{})
		}
		task := &tasks[len(tasks)-1]
		into = map[string]*string{"Head": &task.Head, "Task": &task.Title, "Do": &task.Do, "Done": &task.Done}[found[1]]
		part.WriteString(found[2])
		part.WriteByte('\n')
	}
	flush()
	for i := range tasks {
		t := &tasks[i]
		// Text under the title belongs to what is to be done.
		title, rest, _ := strings.Cut(strings.TrimSpace(t.Title), "\n")
		t.Title = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(title), "**"))
		t.Head = strings.TrimSpace(t.Head)
		t.Do = strings.TrimSpace(rest + "\n" + tidy(t.Do))
		t.Done = tidy(t.Done)
	}
	return strings.TrimSpace(before), tasks
}

// tidy also takes away the closing fence of a list whose opening one was skipped.
func tidy(s string) string {
	s = strings.TrimSpace(s)
	if strings.Count(s, "```")%2 == 1 {
		s = strings.TrimSpace(strings.TrimSuffix(s, "```"))
	}
	return s
}

// Protect continuation lines that would otherwise start another field.
func quoted(line string) bool {
	return strings.HasPrefix(line, "\\") || label.MatchString(line)
}

func body(text string) string {
	lines := strings.Split(text, "\n")
	for i := 1; i < len(lines); i++ {
		if quoted(lines[i]) {
			lines[i] = "\\" + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

// Write is the text of a list, which Read reads back.
func Write(tasks []Task) string {
	var b strings.Builder
	for i, t := range tasks {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("Task: " + t.Title)
		if t.Head != "" {
			b.WriteString("\nHead: " + t.Head)
		}
		b.WriteString("\nDo: " + body(t.Do) + "\nDone: " + body(t.Done) + "\n")
	}
	return b.String()
}
