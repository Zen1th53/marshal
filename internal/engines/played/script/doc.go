// Reads the script of a played engine and finds the reply to a message.
//
// Address: engines/played/script
//
// # The format
//
// A script is plain text. A line is a word, mostly with a colon and a value behind it.
// What belongs to a line stands below it, further in, by spaces. A line that begins with
// # is a remark. A long text stands below its line, each line of it behind a |, as it is.
// Times are written as 500ms, 2s, 1m30s, 5h or 7d.
//
// First comes what the engine is:
//
//	speed: 40ms                       the pause after each piece of text; 40ms when left out
//	starts in: 2s                     how long it needs before it says anything; nothing when left out
//	changes in: 1s                    how long it needs to change the model, the level or the mode
//	remembers                         it goes on with an earlier conversation of its own, whose
//	                                  words are not kept; without this line it has none
//	model: ID | name | about | low, medium*, high
//	                                  one line for each model, the usual one first; the levels
//	                                  can be left out, and * marks the usual one
//	mode: ID | name | about | asks for everything
//	                                  one line for each permission mode, the usual one first;
//	                                  the last part is "asks for everything", "asks for
//	                                  commands", "asks nothing" or "only reads": then it asks for
//	                                  everything, and an edit that does not ask fails
//	context: 18000 of 200000          how full the context is before the first message
//	allowance: 5h limit | 42% | 5h | 2h10m
//	                                  a window of the account: name, use, length, free again in
//	message from: TEXT                what the user said begins behind this text, wherever it
//	                                  stands last; of several lines the first that is found counts
//	paragraph from: TEXT              the same, but it ends at the next empty line
//
// Then come the replies. The first one that fits is played:
//
//	when: ask, choose                 one of these words is in what the user said
//	when it begins: TEXT              the whole message to the engine begins so
//	otherwise                         for every other message; there has to be one
//
// A "when" with nothing below it has the same reply as the next one. The steps of a reply:
//
//	say: TEXT                         text of the answer, piece by piece
//	think: TEXT                       the same as thinking, which ends at the next other step;
//	                                  without a text the engine only thinks
//	wait: 2s
//	read: PATH                        reads a file of the project folder
//	run: COMMAND                      a command that is only shown; nothing is started
//	edit: PATH                        writes the text below it into a file of the project
//	                                  folder, for real
//	use: TITLE                        any other tool, which is only shown
//	call: SERVER TOOL                 really uses a tool that Marshal gave the session; below it
//	                                  "name: value" for each argument, with a whole number as a
//	                                  number, and one in quotes as text
//	ask: QUESTION                     waits for the user's click; below it "choice: NAME | about"
//	                                  with the steps that follow, and "skip" with those for no answer
//	todo                              the list of what there is to do, below it a line for each:
//	                                  [ ] waits, [>] is being done, [x] is done
//	context: 48000 of 200000          how full the context is now
//	usage: 5200 in, 840 out, 3000 cached
//	                                  the tokens of this reply
//	repeat: 60                        plays the steps below it so often
//	fail: SENTENCE                    the reply ends with this failure
//	limit: 90s | POOL                 the reply is refused because a limit is reached that is free
//	                                  again after this time. The same step lets the message through
//	                                  in the minute after that. With a pool it is that of one model
//
// Below read, run, edit and use can stand:
//
//	asks: REASON                      it asks for permission first, unless the mode asks for less;
//	                                  as the second of two models it asks before every edit
//	yes, no                           the steps after the permission; "yes" also when it was not asked
//	took: 2s                          how long it runs
//	print: TEXT                       what a command prints, line by line in that time
//	fails: WHY                        it fails, and an edit then writes nothing
//
// In every text {message} is what the user said, {result} what the last tool of a server
// answered, {n} the count in a repeat and {random} four signs that differ in each reply.
package script
