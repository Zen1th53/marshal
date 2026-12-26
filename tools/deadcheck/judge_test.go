package main

import (
	"slices"
	"strings"
	"testing"
)

func TestJudge(t *testing.T) {
	kept := function{"internal/oak", "Head.Keep", "internal/oak/oak.go", 3}
	below := function{"internal/oak/bud/leaf", "grow", "internal/oak/bud/leaf/leaf.go", 5}
	beside := function{"internal/oak/budding", "grow", "internal/oak/budding/b.go", 7}
	allow, err := readAllowed("# a comment\n\ninternal/oak: Head.Keep, Head.Gone: a reason: with a colon\ninternal/oak/bud/...: *: another\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/oak/budding/b.go:7: nothing reaches grow",
		"unreachable.txt:3: Head.Gone in internal/oak is reached or gone; take it out of the list",
	}
	if got := judge([]function{kept, below, beside}, allow); !slices.Equal(got, want) {
		t.Fatalf("got %s", strings.Join(got, "\n"))
	}
	if _, err := readAllowed("internal/oak: Head.Keep:"); err == nil {
		t.Fatal("a line without a reason is accepted")
	}
}

func TestOnEvery(t *testing.T) {
	both := function{"a", "both", "a/a.go", 1}
	macOnly := function{"a", "macOnly", "a/a.go", 2}     // Linux reaches it
	inMacFile := function{"a", "other", "a/a_mac.go", 3} // Linux does not have it
	got := onEvery(map[string][]function{"darwin": {both, macOnly, inMacFile}, "linux": {both}},
		func(system, file string) bool { return system == "darwin" || file == "a/a.go" })
	if !slices.Equal(got, []function{both, inMacFile}) {
		t.Fatalf("got %v", got)
	}
}
