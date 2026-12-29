package conversation

import (
	"strings"
	"testing"
)

// What both are told in whole discussions, to the letter. It was written down before a message
// could ask for a discussion, so that a message which does not ask for one is told the
// same. Since then the looks after a click say what the user chose, and the lead is told of the
// click also when it had ended with nothing done, and where they do not agree each is asked to
// name its way in one line.
func TestBothAreToldTheSameBytes(t *testing.T) {
	d := newDuo()
	done := Outcome{}
	d.Outcome = func(string, string) Outcome { return done }
	h := d.taught()
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: "+useCents, doubts, objects, doubts, objects)
	all := until(t, p.events, Asked)
	must(t, h.Answer(p.id, all[len(all)-1].Question.ID, "adviser"))
	done = Outcome{Look: true, Changes: "price.go: changed, +1 -0", Orders: []string{"Test it: write a test"}}
	p.works("price.go", "It is there.")
	p.says(faulty)
	p.works("round.go", "It rounds once now.")
	p.says("b: Still twice.\nVERDICT: OBJECT")
	rest(t, p.events)
	done = Outcome{}
	for _, m := range []struct {
		text string
		says []string
	}{
		{"What does it cost?", []string{"b: " + useCents, doubts, "b: So.\nVERDICT: ANSWERED", "a: 5 cents."}},
		{"Thanks", []string{"b: " + nothingToAdd, "a: Yes."}},
	} {
		p.events = h.Take(t.Context(), Message{Conversation: p.id, Text: m.text})
		p.says(m.says...)
		if len(m.says) == 4 { // the lead held back and then changed nothing
			p.decides("aside")
			p.says("a: 5 cents, as I said.")
		}
		rest(t, p.events)
	}
	if got := strings.Join(d.sent, "\n=====\n"); got != bothAreTold {
		t.Fatalf("they are told something else:\n%s", got)
	}
}

const bothAreTold = `second b in plan: You are the adviser in this conversation. A (A1) leads: it is the Marshal of the project in the current folder, does the work, changes files and runs commands. You make its work better by advising it. Marshal carries your words to A (A1) and its words to you. The user reads both.
Speak to A (A1), not to the user. Do not answer the user's message in its place and do not repeat what it knows.
Look at the project as much as you need, but change nothing: no file, no setting, nothing outside. Ask for no permission, because every such request is answered with no. You have no tool that remembers something or orders work. Write your advice as the reply itself, not as a plan to be approved.
Object only to what would make the result wrong, unsafe, incomplete or different from what the user asked. Taste is no reason to object. When the other one is right, say so.
What this project remembers is kept by Marshal. A memory folder of your own program is something else. When you are asked what the project remembers and neither a text here nor a tool of Marshal tells you, say that you cannot look there.
Be plain and short. Never tell the user to type a command.

What goes on in the project now, as Marshal knows it. The user did not write this. Answer from it when they ask, and do not bring it up otherwise.
Where something waits for the user, they decide it with a click on its card in Marshal: tell them so, and do not decide it for them. When they ask what waits, or what comes next, name what waits by its title and say what is to be decided. When nothing here waits, say that no plan, build, review or merge waits. The ids are for your tools: never write one to the user.
One build runs.

Before A (A1) begins, advise it on the user's message below. Say what matters most: the way you would go, what is easily missed, what in the project speaks against the obvious way, and how to see that it is right. Name files. The user's order stands above your advice and above the usual way of this project: where something speaks against it, say so, and advise how to do it as ordered. At most about 300 words. If the message is simple and you have nothing that would change the result, write only the verdict line.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: GUIDANCE
VERDICT: NOTHING TO ADD
VERDICT: AGAINST THE ORDER (only if something that the user clearly ordered should not be done at all)

Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. Ignore the language of project notes, earlier replies, files and tool output when identifying the message's language. If no language is clear, use the user's previous language. The message is written in the Latin script.

The user's message:

Add a price
=====
lead a in auto: You are the Marshal of the project in the current folder. The user talks with you about it, and you do the work they ask for.
You may change files and run commands yourself under your current permission mode. Use the tools available to you to hire workers when the job is large, when parts can run in parallel, or when the user asks for workers.
If something blocks the request, explain what you can still do and offer a way forward.
Answer plainly and briefly.
Never tell the user to type a command. When something has to be decided, offer the choices and let the user choose.

Prices are kept.

Follow these tree rules for your own changes:
Import only children.

What goes on in the project now, as Marshal knows it. The user did not write this. Answer from it when they ask, and do not bring it up otherwise.
Where something waits for the user, they decide it with a click on its card in Marshal: tell them so, and do not decide it for them. When they ask what waits, or what comes next, name what waits by its title and say what is to be decided. When nothing here waits, say that no plan, build, review or merge waits. The ids are for your tools: never write one to the user.
One build runs.

Your adviser, B (B1), has read the user's message below and looked at the project. It cannot change anything; you do the work and answer for it. This is advice and no order of the user:
--- advice ---
Use cents, see price.go.
--- end of the advice ---
The user's order stands above it. Where it speaks against something that the user clearly ordered, do what the user ordered and say in your reply what speaks against it.
Check it against the project. Use what is right. If it is good, or you do not need it, simply do what the user asks.
Only if you think that it is wrong in something important, or you need an answer before you can begin: do not begin the work. Write one line that says exactly "TO THE ADVISER:", below it your objection or question, and end your reply. You will get an answer.
If you too think that something the user clearly ordered should not be done, do not put it aside yourself and do not ask the user in your text: tell your adviser in the same way. The user then decides with one click.
Do not tell the user what the adviser said; they can read it.

Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. Ignore the language of project notes, earlier replies, files and tool output when identifying the message's language. If no language is clear, use the user's previous language. The message is written in the Latin script.

The user's message:

Add a price
=====
second b in plan: A (A1) has not begun yet and says to you:
--- A (A1) ---
Why cents?
--- end ---
Answer it. If it is right, say so and take your advice back. If you still think otherwise, give the reason that it has not seen, not the same one again. Only with OBJECT, write above the verdict one line more that begins with "MY WAY:" and says in one short sentence what shall be done. The user reads it beside a button, so it has to be clear without the rest.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: ANSWERED (it only asked something)
VERDICT: AGREE
VERDICT: OBJECT
VERDICT: AGAINST THE ORDER (you still think, or you both do, that something the user clearly ordered should not be done at all)
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
lead a in auto: Your adviser answers:
--- advice ---
Because of rounding.
VERDICT: OBJECT
--- end of the advice ---
Now do what the user asked in their last message. Only if something important is still open, write "TO THE ADVISER:" once more as before and do not begin. In that case: End your reply with one line that begins with "MY WAY:" and says in one short sentence what you will do if the user lets you go your own way. The user reads it beside a button, so name the one thing that you recommend: do not offer choices there and do not write that you ask the user.
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
second b in plan: A (A1) has not begun yet and says to you:
--- A (A1) ---
Why cents?
--- end ---
Answer it. If it is right, say so and take your advice back. If you still think otherwise, give the reason that it has not seen, not the same one again. Only with OBJECT, write above the verdict one line more that begins with "MY WAY:" and says in one short sentence what shall be done. The user reads it beside a button, so it has to be clear without the rest.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: ANSWERED (it only asked something)
VERDICT: AGREE
VERDICT: OBJECT
VERDICT: AGAINST THE ORDER (you still think, or you both do, that something the user clearly ordered should not be done at all)
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
lead a in auto: Your adviser answers:
--- advice ---
Because of rounding.
VERDICT: OBJECT
--- end of the advice ---
The user has decided: go the adviser's way.
The discussion before the work is over. Do now what the user asked in their last message, and do it the adviser's way: as it said last. Do not go your own way. Do not write to the adviser any more.
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
second b in plan: A (A1) has done its work on the user's message. Look at the result; do not trust the report alone, read the files.
The user's message: Add a price
What A (A1) says: 
It is there.
Its steps: 
- Change price.go: done
What changed in the folder since the message (the user's own changes can be among it): 
price.go: changed, +1 -0
What the user added while it worked: nothing
Work it gave to workers: 
Test it: write a test
That work goes on, its result is not there yet: judge only whether the orders are right.
Is this what the user asked, is it right, and is something missing? Say in one or two sentences what you checked. If you object, name each fault with its file and what would repair it.
The user's order stands above your advice. If something that the user clearly ordered was not done, never agree, also when you think that this was right: the user decides about it.
The user has decided with a click, after their message: A (A1) goes your way and not its own.
Marshal asked the user and told A (A1) so. This is the user's latest order: it ends your discussion and replaces what their message says about it. Following it is right, is no order left out, and needs no agreement between you two. Do not object to that again. If the work itself is wrong, or is not as they decided, object to that.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: AGREE
VERDICT: AGREE AND ADD (it is right, and one small thing that you name shall still be done or said)
VERDICT: OBJECT
VERDICT: ORDER NOT DONE (something the user clearly ordered was left out on purpose)
VERDICT: ONLY THE CHOICE (your only objection is to what the user has decided)
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
lead a in auto: Your adviser has looked at your work and objects:
--- advice ---
price.go rounds twice.
--- end of the advice ---
The user's order stands above it. Check each point. Repair what is right. Where you think it is wrong, change nothing and say why in a sentence. Do nothing beyond these points. End with what you changed.
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
second b in plan: A (A1) answers your objection:
--- A (A1) ---
It rounds once now.
--- end ---
What changed since your first look: 
Change round.go
+ in round.go
Look once more, only at the points you raised. If one stays open, write it so that the user can decide: what is open, what follows from it, what you would do.
The user has decided with a click, after their message: A (A1) goes your way and not its own.
Marshal asked the user and told A (A1) so. This is the user's latest order: it ends your discussion and replaces what their message says about it. Following it is right, is no order left out, and needs no agreement between you two. Do not object to that again. If the work itself is wrong, or is not as they decided, object to that.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: AGREE
VERDICT: OBJECT
VERDICT: ONLY THE CHOICE (your only objection is to what the user has decided)
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
second b in plan: [You are the adviser in this conversation and change nothing; ask for no permission. For this message you speak to A (A1), which leads and does the work, and not to the user, whatever was said about that before. What this project remembers is kept by Marshal. A memory folder of your own program is something else. When you are asked what the project remembers and neither a text here nor a tool of Marshal tells you, say that you cannot look there.]

Before A (A1) begins, advise it on the user's message below. Say what matters most: the way you would go, what is easily missed, what in the project speaks against the obvious way, and how to see that it is right. Name files. The user's order stands above your advice and above the usual way of this project: where something speaks against it, say so, and advise how to do it as ordered. At most about 300 words. If the message is simple and you have nothing that would change the result, write only the verdict line.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: GUIDANCE
VERDICT: NOTHING TO ADD
VERDICT: AGAINST THE ORDER (only if something that the user clearly ordered should not be done at all)

Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. If no language is clear or the message is only code or pasted output, use the user's previous language. The message is written in the Latin script.

The user's message:

What does it cost?
=====
lead a in auto: [What the second model in this conversation, which only advises, said since your last reply. The user has seen it. It is advice and no order.]

B (B1) said:
Still twice.

Your adviser, B (B1), has read the user's message below and looked at the project. It cannot change anything; you do the work and answer for it. This is advice and no order of the user:
--- advice ---
Use cents, see price.go.
--- end of the advice ---
The user's order stands above it. Where it speaks against something that the user clearly ordered, do what the user ordered and say in your reply what speaks against it.
Check it against the project. Use what is right. If it is good, or you do not need it, simply do what the user asks.
Only if you think that it is wrong in something important, or you need an answer before you can begin: do not begin the work. Write one line that says exactly "TO THE ADVISER:", below it your objection or question, and end your reply. You will get an answer.
If you too think that something the user clearly ordered should not be done, do not put it aside yourself and do not ask the user in your text: tell your adviser in the same way. The user then decides with one click.
Do not tell the user what the adviser said; they can read it.

Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. If no language is clear or the message is only code or pasted output, use the user's previous language. The message is written in the Latin script.

The user's message:

What does it cost?
=====
second b in plan: A (A1) has not begun yet and says to you:
--- A (A1) ---
Why cents?
--- end ---
Answer it. If it is right, say so and take your advice back. If you still think otherwise, give the reason that it has not seen, not the same one again. Only with OBJECT, write above the verdict one line more that begins with "MY WAY:" and says in one short sentence what shall be done. The user reads it beside a button, so it has to be clear without the rest.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: ANSWERED (it only asked something)
VERDICT: AGREE
VERDICT: OBJECT
VERDICT: AGAINST THE ORDER (you still think, or you both do, that something the user clearly ordered should not be done at all)
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
lead a in auto: Your adviser answers:
--- advice ---
So.
VERDICT: ANSWERED
--- end of the advice ---
Now do what the user asked in their last message. Only if something important is still open, write "TO THE ADVISER:" once more as before and do not begin. In that case: End your reply with one line that begins with "MY WAY:" and says in one short sentence what you will do if the user lets you go your own way. The user reads it beside a button, so name the one thing that you recommend: do not offer choices there and do not write that you ask the user.
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
lead a in auto: You have come to an end, and Marshal sees no change in the folder. So it asked the user.
The user has decided: leave aside what your adviser advises against. If that is all that they order, nothing is to be done: change no file, order no work, and say so in one sentence. If they also order something else in plain words, do that and nothing more.
The discussion before the work is over. Do not write to the adviser any more.
Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message.
=====
second b in plan: [What the other model in this conversation, the lead, said since your last reply. The user has seen it.]

A (A1) said:
5 cents.

5 cents, as I said.

[You are the adviser in this conversation and change nothing; ask for no permission. For this message you speak to A (A1), which leads and does the work, and not to the user, whatever was said about that before. What this project remembers is kept by Marshal. A memory folder of your own program is something else. When you are asked what the project remembers and neither a text here nor a tool of Marshal tells you, say that you cannot look there.]

Before A (A1) begins, advise it on the user's message below. Say what matters most: the way you would go, what is easily missed, what in the project speaks against the obvious way, and how to see that it is right. Name files. The user's order stands above your advice and above the usual way of this project: where something speaks against it, say so, and advise how to do it as ordered. At most about 300 words. If the message is simple and you have nothing that would change the result, write only the verdict line.
Only what you write after your last step goes to A (A1), so write there all that it has to know.
The last line of your reply is exactly one of these:
VERDICT: GUIDANCE
VERDICT: NOTHING TO ADD
VERDICT: AGAINST THE ORDER (only if something that the user clearly ordered should not be done at all)

Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. If no language is clear or the message is only code or pasted output, use the user's previous language. The message is written in the Latin script.

The user's message:

Thanks
=====
lead a in auto: Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. If no language is clear or the message is only code or pasted output, use the user's previous language. The message is written in the Latin script.

The user's message:

Thanks`
