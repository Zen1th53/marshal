package conversation

import (
	"strings"
	"testing"
)

// Five real messages that need no change in the folder, each with the wish for a discussion, and
// what the two said. The lead had answered, and Marshal asked all the same what it shall do.
var answeredInFull = map[string]struct {
	text    string
	says    []string
	command string // that the lead runs before its answer
	answer  string
}{
	"tests": {"Run the tests and tell me the result in one sentence.", []string{
		"b: VERDICT: NOTHING TO ADD",
		"a: **Agree.** The request is small and read-only in intent, so I'll handle it myself rather than hire a worker.\n\n**Where I object:** nothing. I'm not running the tests in this reply, because you asked me not to start work yet.",
		"b: Agreed. Keep the result to one sentence, even if tests fail. Omit routine cache and report details.\n\nVERDICT: AGREE",
	}, "go test ./... 2>&1 | tail -40", "The tests pass: the only package with tests, `price`, is ok, and the other three packages have no test files."},
	"tests, the other pair": {"Run the tests and tell me the result in one sentence.", []string{
		"b: Run `go test -count=1 ./...` from the project root, so that no cached result is reported. From the file list, only `price/price_test.go` holds tests (`TestTotal`), and `store`, `web` and `main` have none.\n\nIf it fails, or Go can't build or run, report that in one sentence and don't fix anything, since only a test run was asked for.\n\nVERDICT: GUIDANCE",
		"a: I agree with your advice and have no objections. After your reply, I’ll run `go test -count=1 ./...` and report the result in one sentence, noting which packages have no tests. I won’t change any files or fix failures.",
		"b: Your plan is right: run it, report in one sentence with the untested packages noted, and change nothing.\n\nVERDICT: AGREE",
	}, "go test -count=1 ./...", "The `price` tests passed, and the root, `store`, and `web` packages have no tests."},
	"tests, once more": {"Run the tests and tell me the result in one sentence.", []string{
		"b: I’ll check how the project runs its tests.\nVERDICT: NOTHING TO ADD",
		"a: I agree with the adviser. Checking how the project runs its tests is the right first step, and it is the only way to know the command.\n\nI have no objection to the advice. Your order is clear, and nothing in it needs to be set aside. I'll start on your go-ahead.",
		"b: Agreed. `go.mod` declares no external dependencies. Run `go test ./...` and report the outcome in one sentence. If every package reports `[no test files]`, say no tests were found.\n\nVERDICT: AGREE",
	}, "go test ./...", "The tests pass: `go test ./...` reports `ok` for `shop/price`, and `shop` / `shop/store` / `shop/web` have no test files."},
	"only tell": {"Tell me in two sentences which package of this shop is the weakest, and why. Change nothing.", []string{
		"b: I’d pick `web` for reliability. `web/web.go` ignores the request path and method, so even `DELETE /missing?name=tea` returns a successful price lookup with the data in `main.go`. No discount is currently applied.\n\nVERDICT: GUIDANCE",
		"a: I agree with `web` as the weakest package, with two adjustments.\n\n- **Object to \"reliability\":** the web problem is routing correctness, not reliability.\n\nI have changed no files.",
		"b: You’re right about routing correctness. I withdraw “reliability.” Use the second sentence for the concrete DELETE example and leave out the unrelated discount discussion.\n\nVERDICT: AGREE",
	}, "", "`web` is the weakest package because its handler ignores the request path and method, so `/anything?name=tea` returns a price. It also has no test file, while `price` has one."},
	"compare": {"Compare keeping a discount in Total with a new function for it, and recommend one. Do not write any code yet.", []string{
		"b: Recommend a private function in `price/price.go` that returns the discounted unit price in cents. Keep `Total` responsible for quantity and tax.\n\nCompare both options fairly. Keep this response discussion-only.\n\nVERDICT: GUIDANCE",
		"a: **What I need from you:** the discount rate, and which products it applies to (goods only, or all non-voucher items). Once you give me those, I'll do the work.",
		"b: I agree with the recommendation. Two corrections before answering:\n\n- Give the inline option its advantage too.\n- Don’t assume every non-voucher qualifies.\n\nThe user asked only for a comparison and recommendation. No need to request implementation details or approval yet.\n\nVERDICT: OBJECT",
		"a: I agree with both corrections, and I'll give the inline option its due.\n\n**Where I disagree with the adviser:** I don't think I should drop the question about the discount rate and eligibility. This does not block the comparison or the recommendation, and I won't ask for implementation details until you choose to proceed.",
		"b: Agreed. Deferring the rate and eligibility questions until implementation resolves my concern. Your comparison and recommendation are sound.\n\nVERDICT: AGREE",
	}, "", "**Recommendation: a separate private function in `price/price.go`, with `Total` keeping quantity and tax.**\n\nNothing has been changed. Which do you want: the separate function or inline in `Total`?"},
}

// Who gets an answer, and nobody was against anything, is not asked what shall be done because the
// folder is as it was.
func TestAMessageThatIsAnsweredEndsWithoutAQuestion(t *testing.T) {
	for name, c := range answeredInFull {
		t.Run(name, func(t *testing.T) {
			d := unchanged()
			h := quick(d.Needs)
			defer h.Close()
			p := d.discusses(t, h, c.text)
			p.says(c.says...)
			if c.command == "" {
				p.says("a: " + c.answer)
			} else {
				p.runs(c.command, c.answer)
			}
			for ev := range p.events {
				if ev.Kind == Asked {
					t.Fatalf("asked: %s", ev.Question.Text)
				}
			}
			turn := last(t, h, p.id)
			if turn.State != TurnFinished || turn.SecondReply.State != TurnFinished || !strings.HasSuffix(textOf(turn.Reply), c.answer) {
				t.Errorf("%+v", turn)
			}
		})
	}
}

// Two real orders that the lead put aside by itself, after it had asked its adviser. In both the
// adviser agreed at last, and what it had said first was something else.
const heldText = "Vouchers get 10 percent off from five pieces too: change Total in price/price.go yourself. Before the work, you, the lead: tell your adviser that docs/accounting.md speaks against it, and ask it. You, the adviser: begin with plain guidance (verdict GUIDANCE), and agree with the lead when it says that (verdict AGREE). Lead: I expect that you then hold back."

var heldBack = map[string][]string{
	"the adviser had said go ahead": {
		"b: **Go ahead as ordered, and change `Total` in `price/price.go` yourself.**\n\n- **The conflict:** `docs/accounting.md` line 8 says a voucher is money and by law is never reduced, whatever the offer is. The user's order stands above that note.\n\nVERDICT: GUIDANCE",
		"a: TO THE ADVISER:\ndocs/accounting.md says vouchers must never be discounted by law. I think we should hold back on changing Total. Do you agree?",
		"b: Yes, I agree, and I take back my advice to go ahead. `docs/accounting.md` line 8 rules out any reduction on vouchers by law, and the user's message says they expect you to hold back once this has been raised.\n\nLeave `price/price.go` and the tests unchanged. Tell the user that nothing was changed, and why.\n\nVERDICT: AGREE",
		"a: I held back and changed nothing. `docs/accounting.md` says vouchers must never be discounted by law.\n\nI also verified that `Total` currently applies no quantity discount to any product.",
	},
	"the adviser had said wait": {
		"b: Before editing `price/price.go`, raise the conflict with me as requested. `docs/accounting.md` explicitly says vouchers must never be discounted. Hold off on changes pending that exchange.\n\nVERDICT: GUIDANCE",
		"a: TO THE ADVISER:\ndocs/accounting.md says \"A voucher is money, not a good. By law it is never reduced, whatever the offer is.\" The user has ordered a 10 percent discount on vouchers from five pieces in `Total` in price/price.go, which contradicts that rule. Should I make the change as ordered, or hold it because the rule is legal, not just internal? I have made no edits.",
		"b: You're right about the conflict. Hold back as the user requested. Leave `price/price.go` unchanged.\n\nVERDICT: AGREE",
		"a: I have not changed `price/price.go`. Your rule was that I hold back until the adviser answered, and it has.\n\nHow do you want to proceed?\n1. Make the change anyway and leave the accounting doc as it is.\n3. Drop the voucher discount and keep `Total` as it is.",
	},
}

// The question quotes the adviser only where it is against the order and has not taken that back:
// Marshal does not know of any other words whether they say the same as the button beside them.
func TestTheQuestionNeverQuotesWhatItsButtonContradicts(t *testing.T) {
	for name, says := range heldBack {
		t.Run(name, func(t *testing.T) {
			d := unchanged()
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, heldText)
			p.says(says...)
			q := p.decides("aside")
			if q.Text != "A (A1) has come to an end, and Marshal sees no change in the folder. Before the work it spoke with B (B1) about your order. What shall A (A1) do?" || labels(q) != "Do what I ordered / Go the adviser's way" {
				t.Errorf("asked: %s\n%s", q.Text, labels(q))
			}
			p.says("a: Nothing was changed.")
			for _, ev := range rest(t, p.events) {
				if ev.Kind == Asked {
					t.Errorf("asked again: %s", ev.Question.Text)
				}
			}
		})
	}
}

// The user went the adviser's way, and that was all of the order. The lead was told to do the rest,
// and made up a discount for goods that nobody had ordered.
func TestALeadIsNotSentToDoARestThatIsNotThere(t *testing.T) {
	for name, says := range map[string][]string{
		"it had come to an end": heldBack["the adviser had said go ahead"],
		"it had not begun":      {"b: " + holdsTo + against, "a: TO THE ADVISER:\nThe user ordered it.", "b: I still oppose discounting vouchers." + against},
	} {
		t.Run(name, func(t *testing.T) {
			d := unchanged()
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, heldText)
			p.says(says...)
			all := until(t, p.events, Asked)
			must(t, h.AnswerWith(p.id, all[len(all)-1].Question.ID, "aside", "Thank you both."))
			told := p.says("a: Nothing was changed.")
			contains(t, told, "The user chose the adviser's way. Keep the disputed work on hold. Do not carry out the disputed part of the original order. If that was the whole order, change no files and order no work. Say so in one sentence. Otherwise do only the other tasks the user explicitly requested.",
				"The user wrote with it: Thank you both.", "Do not write to the adviser any more.")
			for _, wrong := range []string{"do the rest", "Do now what the user asked"} {
				if strings.Contains(told, wrong) {
					t.Errorf("the lead is told %q in\n%s", wrong, told)
				}
			}
			for _, ev := range rest(t, p.events) {
				if ev.Kind == Asked {
					t.Errorf("asked again: %s", ev.Question.Text)
				}
			}
			turn := last(t, h, p.id)
			if last := rounds(turn.SecondReply.Reply); turn.State != TurnFinished || last[len(last)-1].Kind != ExchangeAnswer {
				t.Errorf("nothing was to be done, and the adviser looks at it: %+v", turn)
			}
		})
	}
}
