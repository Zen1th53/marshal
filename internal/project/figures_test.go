package project

import (
	"reflect"
	"testing"
	"time"
)

func TestFigures(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	if all, err := p.Figures(); err != nil || len(all) != 0 {
		t.Errorf("%+v, %v", all, err)
	}
	for i := range 130 { // only the last hundred count
		if err := p.KeepTime(FigureCheck, "go test ./...", time.Duration(i)*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.KeepMemory("Marshal", 5e9); err != nil {
		t.Fatal(err)
	}
	if p.KeepTime(FigureMemory, "x", 1) == nil || p.KeepTime(FigureLimit, "x", -1) == nil {
		t.Error("a figure that makes no sense is kept")
	}
	s := p.FollowSilence("codex")
	time.Sleep(20 * time.Millisecond)
	s.Waiting()
	time.Sleep(200 * time.Millisecond)
	s.Heard()
	if err := s.End(); err != nil || s.End() != nil {
		t.Fatal(err)
	}
	all, err := openIn(t, dir, folder).Figures()
	if err != nil || len(all) != 3 {
		t.Fatalf("%+v, %v", all, err)
	}
	quiet := all[1]
	if quiet.Kind != FigureSilence || quiet.About != "codex" || quiet.Count != 1 || quiet.Longest < 20*time.Millisecond || quiet.Longest > 180*time.Millisecond {
		t.Errorf("%+v", quiet)
	}
	for i := range all {
		if all[i].Last.IsZero() {
			t.Errorf("%+v", all[i])
		}
		all[i].Last = time.Time{}
	}
	want := []Figure{{Kind: FigureCheck, About: "go test ./...", Count: 100, Usual: 79 * time.Second, Longest: 129 * time.Second}, quiet,
		{Kind: FigureMemory, About: "Marshal", Count: 1, UsualMemory: 5e9, LargestMemory: 5e9}}
	want[1].Last = time.Time{}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("%+v", all)
	}
}
