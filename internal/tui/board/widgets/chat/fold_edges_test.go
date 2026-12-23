package chat

import (
	"strings"
	"testing"
)

func foldLine(v *View) (string, int) {
	lines, _, col := v.Render(120, 1, Style{Unicode: true})
	return lines[0], col
}

// Text before, between and after two folded pastes stays readable, and all of
// it goes out in its order.
func TestFoldsWithTextAroundThem(t *testing.T) {
	one, two := "a\nb\nc\nd", strings.Repeat("x", FoldBytes+1)
	var v View
	v.SetFocused(true)
	v.Insert("see ")
	v.InsertPaste(one)
	v.Insert(" and ")
	v.InsertPaste(two)
	v.Insert(" now")
	if line, _ := foldLine(&v); line != "› see [Pasted 4 lines] and [Pasted 801 characters] now" {
		t.Fatalf("painted %q", line)
	}
	// Typing in front of both moves them and folds nothing open.
	v.Home()
	v.Insert("ok ")
	if line, col := foldLine(&v); line != "› ok see [Pasted 4 lines] and [Pasted 801 characters] now" || col != 6 {
		t.Fatalf("painted %q, caret %d", line, col)
	}
	if got := v.Take(); got != "ok see "+one+" and "+two+" now" {
		t.Fatalf("sent %q", got)
	}
	if line, _ := foldLine(&v); strings.Contains(line, "Pasted") {
		t.Fatalf("a fold stayed after the message went: %q", line)
	}
}

// A paste under both limits is no fold.
func TestShortPasteIsNotFolded(t *testing.T) {
	for _, c := range []struct {
		paste string
		folds bool
	}{
		{"a\nb\nc", false}, {"a\nb\nc\n", false}, {"a\nb\nc\nd", true},
		{strings.Repeat("x", FoldBytes), false}, {strings.Repeat("x", FoldBytes+1), true},
	} {
		var v View
		v.SetFocused(true)
		v.InsertPaste(c.paste)
		if line, _ := foldLine(&v); strings.Contains(line, "[Pasted") != c.folds {
			t.Errorf("%d bytes, %d line ends: painted %q", len(c.paste), strings.Count(c.paste, "\n"), line)
		}
	}
}

// Delete at the start of a fold takes the whole paste; a cut through it shows
// what is left in full.
func TestDeleteAtAFold(t *testing.T) {
	const paste = "a\nb\nc\nd"
	fill := func() *View {
		v := &View{}
		v.SetFocused(true)
		v.Insert("x")
		v.InsertPaste(paste)
		v.Insert("y")
		v.Home()
		v.Move(1)
		return v
	}
	v := fill()
	v.Delete()
	if v.Text() != "xy" || v.Cursor() != 1 {
		t.Fatalf("Delete left %q, caret %d", v.Text(), v.Cursor())
	}
	v = fill()
	v.Splice(1, 3, "") // the first line of the paste
	if line, _ := foldLine(v); v.Text() != "xb\nc\ndy" || line != "› xb↵c↵dy" {
		t.Fatalf("a cut paste: %q, painted %q", v.Text(), line)
	}
	// Delete before the fold only moves it.
	v = fill()
	v.Home()
	v.Delete()
	if line, _ := foldLine(v); line != "› [Pasted 4 lines]y" {
		t.Fatalf("painted %q", line)
	}
}

// The word behind a fold is completed there: the splice changes nothing of the
// paste, and FoldEnd says where it ends.
func TestCompletionBehindAFold(t *testing.T) {
	const paste = "a\nb\nc\n@d"
	var v View
	v.SetFocused(true)
	v.InsertPaste(paste)
	v.Insert(" @fi")
	end := len([]rune(paste))
	if v.FoldEnd() != end {
		t.Fatalf("the fold ends at %d, want %d", v.FoldEnd(), end)
	}
	v.Splice(end+1, v.Cursor(), "@file.go ")
	if line, _ := foldLine(&v); line != "› [Pasted 4 lines] @file.go" && line != "› [Pasted 4 lines] @file.go " {
		t.Fatalf("painted %q", line)
	}
	if v.Text() != paste+" @file.go " {
		t.Fatalf("the draft is %q", v.Text())
	}
	v.Home()
	if v.FoldEnd() != 0 {
		t.Fatal("a fold behind the caret counts as one before it")
	}
}

// A line longer than the row shows the part before the caret, and what is right
// of the caret as far as there is room.
func TestLongLineWithTheCaretInTheMiddle(t *testing.T) {
	var v View
	v.SetFocused(true)
	v.Insert(strings.Repeat("a", 30) + strings.Repeat("b", 30))
	v.Move(-30)
	lines, _, col := v.Render(20, 1, Style{Unicode: true})
	if want := "› " + strings.Repeat("a", 17); !strings.HasPrefix(lines[0], want) || strings.Contains(lines[0], strings.Repeat("a", 18)) || col != 20 {
		t.Fatalf("painted %q, caret %d", lines[0], col)
	}
	v.Home()
	if lines, _, col = v.Render(20, 1, Style{Unicode: true}); !strings.HasPrefix(lines[0], "› aaa") || col != 3 {
		t.Fatalf("at the start: %q, caret %d", lines[0], col)
	}
}
