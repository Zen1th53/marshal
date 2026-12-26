package goal

import "strings"

const manner = "\nName files relative to the project's folder, and use no Markdown.\n"

// Design is what an engine is told that writes a design. language is a sentence that
// says in which language it writes, here and in Look.
func Design(order, language string) string {
	return `You design work before it is built. ` + language + manner + `Read the project as far as you need and change nothing: no file, no commit.
Write a short design for the order below, for the user to read and change: what is to be built, how it fits into what is there, which places change, what was decided and why, what stays open. Leave out what follows by itself.

The user's order:

` + order
}

// Look is what an engine is told that looks at a plan with fresh eyes.
func Look(plan, language string) string {
	return `You look at a plan with fresh eyes, before anything is built. ` + language + manner + `Read the project as far as you need and change nothing: no file, no commit.
Each task goes to a different worker, who sees only its own task. Look for what is really wrong: something of the order is missing, a task does not fit the project, two tasks change the same places, a task cannot be checked. Leave out matters of taste.
Write one line for each finding, exactly like this. The word Finding and one of the words high, medium and low stay as they are here; Marshal reads them:

Finding: high | the title of the task | what is wrong

When nothing is wrong, write this one line, as it stands here:

No findings.

The plan:

` + plan
}

// Change is added to the message for a plan when the user wants the open tasks changed.
func Change(open string) string {
	return `

There is a plan already. What stands above as the user's order is what the user wants changed in it. Write all open tasks again in the same form, changed as the user wants. A task that stays as it is keeps its title and its text word for word. The open tasks now:

` + open
}

// Notes is what every engine is told of the project beside its own task.
func Notes(requirements, design string) string {
	var b strings.Builder
	if requirements != "" {
		b.WriteString("\n\nWhat always holds in this project; keep to it:\n" + requirements)
	}
	if design != "" {
		b.WriteString("\n\nThe design that the user has agreed to:\n" + design)
	}
	return b.String()
}
