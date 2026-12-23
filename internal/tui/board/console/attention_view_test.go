package console

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

func attentionGrid(t *testing.T, h *attentionHarness, v ThreadView) string {
	t.Helper()
	lines := h.Render(v)
	if len(lines) > v.Rows {
		t.Fatal("dock overflow")
	}
	for i, line := range lines {
		s := threadSGR.ReplaceAllString(line, "")
		if !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.ContainsAny(s, "\u202e\u2066") || uniseg.StringWidth(s) != v.Cols {
			t.Fatalf("bad row %d at %d columns", i, v.Cols)
		}
		lines[i] = s
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestAttentionGolden(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    ThreadView
		keys []string
		bg   string
	}{
		{"waiting-dark-80x24", ThreadView{Cols: 80, Rows: 21}, nil, "232"},
		{"diff-light-120x40", ThreadView{Cols: 120, Rows: 37, Light: true}, []string{"d", "]"}, "231"},
		{"return-ascii-48x30", ThreadView{Cols: 48, Rows: 27, ASCII: true}, []string{"d", "n"}, "232"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newAttentionHarness()
			h.show(attentionReview(t, "read"), attentionHome())
			h.press(tc.keys...)
			if tc.v.ASCII {
				h.paste("Keep the newline")
			}
			got := attentionGrid(t, h, tc.v)
			if tc.v.ASCII && utf8.RuneCountInString(got) != len(got) {
				t.Fatal("non-ASCII chrome")
			}
			if !strings.Contains(h.Render(tc.v)[0], ";48;5;"+tc.bg+"m") {
				t.Fatal("missing theme")
			}
			want, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board", "console", "attention-"+tc.name+".golden"))
			if err != nil {
				t.Fatal(err)
			}
			if string(want) != got {
				t.Fatalf("dock mismatch\n%s", got)
			}
		})
	}
}

func TestAttentionDiffAndResize(t *testing.T) {
	it := attentionReview(t, "read")
	it.Files[0] = AttentionFile{"界.go", strings.Repeat("+界 e\u0301\n", 60) + "-last"}
	h := newAttentionHarness()
	h.show(it, attentionHome())
	h.press("d")
	for range 20 {
		h.press("pgdown")
	}
	s := h.draw()
	for _, text := range []string{"− last", it.Card.Summary, "j/k more", "y enter", "n enter", "[ ] files", "pending"} {
		if !strings.Contains(s, text) {
			t.Fatal(s)
		}
	}
	h.press("]")
	if !strings.Contains(h.draw(), "output_test.go") {
		t.Fatal("file change")
	}
	h.press("[")
	if !strings.Contains(h.draw(), "界.go") {
		t.Fatal("file offset carried over")
	}
	for _, cols := range []int{120, 48, 30, 18, 8, 1, 80} {
		for _, rows := range []int{0, 1, 4, 9, 21} {
			attentionGrid(t, h, ThreadView{Cols: cols, Rows: rows, ASCII: cols == 48})
		}
	}
	// Beside the conversation the diff is a pane of its own, and the card stays whole.
	h.Aside = true
	card, pane := strings.Join(h.Render(ThreadView{Cols: 60, Rows: 21, Plain: true}), "\n"), h.Diff(ThreadView{Cols: 60, Rows: 21, Plain: true})
	if !h.Aside || strings.Contains(card, "界 e") || !strings.Contains(card, "y enter") || len(pane) != 21 || !strings.Contains(strings.Join(pane, "\n"), "+ 界 e") {
		t.Fatal(card, pane)
	}
	for _, line := range pane {
		if uniseg.StringWidth(line) != 60 {
			t.Fatalf("%q", line)
		}
	}
	h.Aside = false
	h.press("n")
	h.paste(strings.Repeat("界", 100) + "tail")
	attentionGrid(t, h, ThreadView{Cols: 8, Rows: 2})
	h.Handle(AttentionKey{Key: "enter", Target: h.Target(), Deliberate: true})
	if len(h.answers) > 0 {
		t.Fatal("hidden note sent")
	}
	if s := attentionGrid(t, h, ThreadView{Cols: 48, Rows: 9}); !strings.Contains(s, "tail") || !strings.Contains(s, "esc cancel") {
		t.Fatal(s)
	}
	h.press("esc", "esc")
	if !strings.Contains(h.draw(), it.Card.Summary) {
		t.Fatal("did not return to card")
	}
}

func TestAttentionPresentation(t *testing.T) {
	h := newAttentionHarness()
	it := attentionReview(t, "read")
	it.Card.Link = "hidden-link"
	it.Card.Refs = []string{"hidden-ref"}
	it.Card.Binding = "hidden-binding"
	it.Card.Summary = "wide 界\x1b[2J\u202e"
	it.Card.Lines = []vm.CardLine{{Text: "Read this", Ref: "hidden-line"}}
	h.hooks.Supports = nil
	h.show(it)
	s := attentionGrid(t, h, ThreadView{Cols: 48, Rows: 20})
	if strings.Contains(s, "hidden-") || strings.Contains(s, "y enter") || strings.Contains(s, "n enter") || !strings.Contains(s, "Read this") {
		t.Fatal(s)
	}
	h.press("y", "enter", "n", "enter")
	if len(h.answers) > 0 {
		t.Fatal("unsupported action")
	}
}

func TestAttentionNumberedAsk(t *testing.T) {
	h := newAttentionHarness()
	d := vm.Decision{Kind: "ask", Title: "Keep the column?", Revision: "ask", Choices: []vm.Choice{
		{ID: "card.choose", Value: "ask:0", Key: "1", Label: "Keep"},
		{ID: "card.choose", Value: "ask:1", Key: "2", Label: "Drop"},
	}}
	it, _ := AttentionDecision(d, nil)
	h.show(it)
	h.press("enter", "2")
	if len(h.answers) > 0 {
		t.Fatal("plain Enter decided")
	}
	h.press("enter")
	if len(h.answers) != 1 || h.answers[0].Choice != d.Choices[1] {
		t.Fatal("wrong ask choice")
	}
}
