package webboard

import "testing"

// A reply that repeats Marshal's own answer to the engine's tool shows what it
// says in words, whole or cut off, and nothing else of a reply changes.
func TestReplyShowsNoMachineText(t *testing.T) {
	states := "Task states now: order-1 being built. Do not state a task's merge state from memory."
	for in, want := range map[string]string{
		`I ordered it. Marshal's receipt: Proposal applied.` + states + `{"occurrence_id":"mcp:1","state":"applied","reason":"Order task order-1 (Make a.txt) added to a new run and a worker is building it"}`: "I ordered it. Order task order-1 (Make a.txt) added to a new run and a worker is building it.",
		`I ordered it. Marshal's receipt: Proposal applied.` + states + ` {"occurrence_id":"mcp:1","state":"applied","reason":"Order task order-1 (Make \"a\") added to a …`:                                    `I ordered it.`,
		`I tried. {"occurrence_id":"mcp:1","state":"rejected","reason":"The run is pa…`:                                                                                                                         "I tried. The run is pa…",
		`{"occurrence_id":"mcp:1","state":"applied","reason":"Order task or…`:                                                                                                                                   "Order task or…",
		`Marshal's receipt: Proposal not applied. {"occurrence_id":"mcp:1","state":"rejected"}`:                                                                                                                 "It was not done.",
		"One.\n\n{\"occurrence_id\":\"mcp:1\",\"state\":\"applied\",\"reason\":\"Ordered\"}\n\nTwo {\"a\":1}.":                                                                                                  "One.\n\nOrdered.\n\nTwo {\"a\":1}.",
		"One. {\"occurrence_id\":\"mcp:1\",\"rea\n\nTwo.":                                                                                                                                                       "One.\n\nTwo.",
		"The file has {\"state\":\"applied\"}; Proposal applied.":                                                                                                                                               "The file has {\"state\":\"applied\"}; Proposal applied.",
		"It is done. " + states: "It is done.",
	} {
		if got := plainReply(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
