package model

import "testing"

func TestMemoryCategoryOfFallbacks(t *testing.T) {
	cases := []struct {
		name string
		rec  MemoryRecordV2
		want MemoryCategory
	}{
		{"ext meta wins", MemoryRecordV2{Kind: MemoryKindDecision, Source: MemorySource{Kind: "egm"}, ExtMeta: map[string]any{"category": "preference"}}, MemoryCategoryPreference},
		{"invalid ext meta falls through to egm", MemoryRecordV2{Source: MemorySource{Kind: "egm"}, ExtMeta: map[string]any{"category": "Decision"}}, MemoryCategoryArchitecture},
		{"non-string ext meta ignored", MemoryRecordV2{Kind: MemoryKindDecision, ExtMeta: map[string]any{"category": 3}}, MemoryCategoryDecision},
		{"egm source", MemoryRecordV2{Kind: MemoryKindSemantic, Source: MemorySource{Kind: "egm"}}, MemoryCategoryArchitecture},
		{"decision kind", MemoryRecordV2{Kind: MemoryKindDecision}, MemoryCategoryDecision},
		{"otherwise note", MemoryRecordV2{Kind: MemoryKindSemantic}, MemoryCategoryNote},
	}
	for _, tc := range cases {
		if got := MemoryCategoryOf(tc.rec); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
	for _, c := range MemoryCategories() {
		parsed, ok := ParseMemoryCategory(string(c))
		if !ok || parsed != c {
			t.Fatalf("ParseMemoryCategory(%q) = %q, %v", c, parsed, ok)
		}
	}
	for _, bad := range []string{"", "Decision", " note", "fact"} {
		if _, ok := ParseMemoryCategory(bad); ok {
			t.Fatalf("ParseMemoryCategory(%q) accepted", bad)
		}
	}
	if MemoryCategoryDecision.Kind() != MemoryKindDecision || MemoryCategoryRequirement.Kind() != MemoryKindSemantic || MemoryCategory("").Kind() != MemoryKindSemantic {
		t.Fatal("category kinds")
	}
	agent := MemoryRecordV2{Lifecycle: MemoryDurable, Authority: AuthorityAgent, Scope: "project"}
	if !MemoryAwaitingConfirmation(agent) || MemoryOwnerConfirmed(agent) {
		t.Fatal("agent durable must await confirmation")
	}
	session := agent
	session.Scope = "session"
	if MemoryAwaitingConfirmation(session) {
		t.Fatal("session scope is not awaiting confirmation")
	}
	history := agent
	history.Source.Kind = "external"
	if MemoryAwaitingConfirmation(history) {
		t.Fatal("session history is not awaiting confirmation")
	}
	op := MemoryRecordV2{Lifecycle: MemoryVerified, Authority: AuthorityPolicy}
	if !MemoryOwnerConfirmed(op) || MemoryAwaitingConfirmation(op) {
		t.Fatal("policy verified is confirmed")
	}
	if MemoryOwnerConfirmed(MemoryRecordV2{Lifecycle: MemoryCandidate, Authority: AuthorityOperator}) {
		t.Fatal("candidate is not confirmed")
	}
}
