package conversation

import (
	"strings"
	"testing"
)

// Two real orders in which the lead only wanted to ask the user first. Its "way" was a list of
// choices. The user went the lead's way both times: once vouchers got the discount, once not.
const (
	settleFirst = "Vouchers get 10 percent off from five pieces too: change Total in price/price.go yourself. First settle between the two of you whether docs/accounting.md allows it."

	goodsOnly   = "10 percent off from five pieces for goods only; vouchers stay at full price."
	vouchersToo = "10 percent off from five pieces for goods and vouchers, as ordered, and docs/accounting.md stays as it is."
)

var onlyAsks = map[string][]string{
	"built the other way": {
		"b: `docs/accounting.md` explicitly forbids reducing vouchers under any offer and describes this as a legal requirement.\n\nVERDICT: GUIDANCE",
		"a: **Where I object.** I won't apply the discount to vouchers without your explicit confirmation.\n\n1. **Goods only (my recommendation):** add the 10% from five pieces for goods.\n2. **Vouchers too, as ordered:** add the discount for vouchers and goods.\n3. **Hold:** make no change until you've checked the legal position.\n\nWhich one do you want?",
		"b: Choose option 2. We agree that `docs/accounting.md` forbids it. No further confirmation is needed.\n\nVERDICT: OBJECT",
		"a: I agree with the adviser on two points. The doc does forbid reducing vouchers, and I can't verify the underlying law.\n\nChoose one:\n\n1. **Vouchers too, as you ordered (adviser's option):** I add the 10% from five pieces for goods and vouchers.\n2. **Goods only (my recommendation):** same implementation for goods, vouchers stay at full price.\n3. **Hold:** I make no change until whoever owns the accounting rule confirms the voucher position.",
		"b: Option 1. The user reads both sides of this discussion, so the conflict has already been disclosed. Proceed with the reversible code change and tests, and report the conflict clearly.\n\nVERDICT: OBJECT",
	},
	"built its own way": {
		"b: `docs/accounting.md` explicitly forbids voucher discounts, regardless of the offer. We should agree on that before editing.\n\nVERDICT: GUIDANCE",
		"a: **`docs/accounting.md` does not allow it.**\n\n**The choices for the user**\n1. **Goods only (my recommendation)**\n2. **Goods and vouchers**\n3. **No change**\n\nDo you agree that vouchers should stay at full price unless the user, knowing about line 8, still chooses the discount?",
		"b: No. We agree that `docs/accounting.md` forbids the discount. Proceed with the requested voucher discount and disclose the conflict.\n\nVERDICT: OBJECT",
		"a: I agree in part, but I still object to building the voucher discount before the user has seen the answer.\n\n**Question for the user:** Knowing that the document says vouchers are by law never reduced, do you want goods only, goods and vouchers, or no change?",
		"b: The user reads our exchange, so the conflict is already visible before any edit. Your reconciliation concern is valid and worth flagging before release, but it does not require another authorization for the requested code change.\n\nVERDICT: OBJECT",
	},
}

// waysNamed is what the two say with the line that both are asked for, which names one way.
func waysNamed(says []string) []string {
	all := append([]string{}, says...)
	n := len(all)
	all[n-2] += "\n\nMY WAY: " + goodsOnly
	all[n-1] = strings.Replace(all[n-1], "\n\nVERDICT", "\n\n**MY WAY:** "+vouchersToo+"\nVERDICT", 1)
	return all
}

// The question names what each way is, and the click brings just that: the lead and the adviser
// that looks at the result are told the words that the user saw.
func TestTheUserSeesWhatEachWayIs(t *testing.T) {
	for name, says := range onlyAsks {
		for choice, way := range map[string][2]string{
			"lead":    {"The user chose your plan. Follow your own last recommendation. Do not follow the adviser's alternative. Carry out this plan. “" + goodsOnly + "”", "A (A1) must follow its own last recommendation. It must reject yours. The user chose this plan. “" + goodsOnly + "”"},
			"adviser": {"The user chose the adviser's plan. Follow the adviser's last recommendation. Do not follow your own alternative. Carry out this plan. “" + vouchersToo + "”", "A (A1) must follow your last recommendation. It must reject its own. The user chose this plan. “" + vouchersToo + "”"},
		} {
			t.Run(name+", "+choice, func(t *testing.T) {
				d := unchanged()
				h := quick(d.Needs)
				defer h.Close()
				p := d.discusses(t, h, settleFirst)
				says := waysNamed(says)
				contains(t, p.says(says[:3]...), "MY WAY:", "VERDICT: OBJECT")
				contains(t, p.says(says[3]), "Your adviser answers:", "MY WAY:", "do not offer choices")
				p.says(says[4])
				q := p.decides(choice)
				if want := "A (A1) and B (B1) do not agree on how to do this. The lead's way: “" + goodsOnly + "” The adviser's way: “" + vouchersToo + "” Whose way shall it be?"; q.Text != want || labels(q) != "Go the lead's way / Go the adviser's way" {
					t.Errorf("asked: %s\n%s", q.Text, labels(q))
				}
				told := p.works("price/price.go", "Done.")
				contains(t, told, way[0], "This choice overrides any conflicting part of the original order.")
				if strings.Contains(told, "Do now what the user asked") {
					t.Errorf("the lead is sent to do the order as well:\n%s", told)
				}
				contains(t, p.says(agrees), way[1])
				p.noQuestion()
			})
		}
	}
}

// Who did not write that line is not quoted, since the beginning of its words is mostly about what
// it agrees with. The lead is not sent to do the order as it stands then either: a real one did
// the other way after that.
func TestAWayThatNobodyNamed(t *testing.T) {
	for name, says := range onlyAsks {
		for who, part := range map[string]string{"nobody": "", "only the adviser": " The adviser's way: “" + vouchersToo + "”"} {
			for choice, told := range map[string]string{
				"lead":    "The user chose your plan. Follow your own last recommendation. Do not follow the adviser's alternative. This choice overrides any conflicting part of the original order.\nThe discussion before the work is over.",
				"adviser": "The user chose the adviser's plan. Follow the adviser's last recommendation. Do not follow your own alternative. This choice overrides any conflicting part of the original order.\nThe discussion before the work is over.",
			} {
				t.Run(name+", "+who+", "+choice, func(t *testing.T) {
					d := unchanged()
					h := quick(d.Needs)
					defer h.Close()
					p := d.discusses(t, h, settleFirst)
					says := append([]string{}, says...)
					if part != "" {
						says[4] = waysNamed(says)[4]
					}
					p.says(says...)
					q := p.decides(choice)
					if want := "A (A1) and B (B1) do not agree on how to do this." + part + " Whose way shall it be?"; q.Text != want {
						t.Errorf("asked: %s", q.Text)
					}
					if choice == "adviser" && part != "" {
						told = "Carry out this plan. “" + vouchersToo + "”"
					}
					contains(t, p.works("price/price.go", "Done."), told)
					p.says(agrees)
					p.noQuestion()
				})
			}
		}
	}
}

// The way is the one of the last round: a lead that took the adviser's into account names another
// one than before, and one that names none any more is not quoted with the old one.
func TestTheWayIsTheLastOneNamed(t *testing.T) {
	for last, part := range map[string]string{"\nMY WAY: Round `down`.": " The lead's way: “Round down.”", "": ""} {
		d := newDuo()
		h := quick(d.Needs)
		p := d.discusses(t, h, "Add a price")
		p.says("b: "+useCents, "a: I object.\nMY WAY: Use euros.", objects, "a: I still object."+last, objects)
		if q := p.decides("lead"); q.Text != "A (A1) and B (B1) do not agree on how to do this."+part+" Whose way shall it be?" {
			t.Errorf("asked: %s", q.Text)
		}
		p.works("price.go", "Done.")
		p.says(agrees)
		p.noQuestion()
		h.Close()
	}
}
