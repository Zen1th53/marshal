package hostlog

import "testing"

// Two windows change the same conversation. What one of them says about the
// pin never takes away the name that the other one gave, and the last word on
// each of the two counts.
func TestPinAndNameOfAConversationStayApart(t *testing.T) {
	for _, c := range []struct {
		name    string
		entries []Entry
		want    SessionName
	}{
		{"pin, then name", []Entry{PinSession("a", true), NameSession("a", Payload("Garden"))}, SessionName{true, Payload("Garden")}},
		{"name, then pin", []Entry{NameSession("a", Payload("Garden")), PinSession("a", true)}, SessionName{true, Payload("Garden")}},
		{"unpinned keeps the name", []Entry{PinSession("a", true), NameSession("a", Payload("Garden")), PinSession("a", false)}, SessionName{false, Payload("Garden")}},
		{"the last name counts", []Entry{NameSession("a", Payload("Garden")), PinSession("a", true), NameSession("a", Payload("Shed"))}, SessionName{true, Payload("Shed")}},
		{"an empty name takes it back", []Entry{PinSession("a", true), NameSession("a", Payload("Garden")), NameSession("a", nil)}, SessionName{true, Payload("")}},
		{"another conversation", []Entry{PinSession("b", true), NameSession("b", Payload("Shed"))}, SessionName{}},
		{"a record of another kind", []Entry{NameSession("a", Payload("Garden")), {Kind: "conversation.other", Turn: "a", Payload: Payload("x")}}, SessionName{false, Payload("Garden")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			names := SessionNames{}
			for i, e := range c.entries {
				if err := names.Apply(Record{Seq: uint64(i + 1), Turn: e.Turn, Kind: e.Kind, Payload: e.Payload}); err != nil {
					t.Fatal(err)
				}
			}
			if got := names["a"]; got.Pinned != c.want.Pinned || string(got.Name) != string(c.want.Name) {
				t.Fatalf("%+v, want %+v", got, c.want)
			}
		})
	}
	names := SessionNames{}
	if err := names.Apply(Record{Kind: "conversation.other", Turn: "a"}); err != nil || len(names) != 0 {
		t.Fatalf("an unrelated record named a conversation: %v %v", names, err)
	}
}
