//go:build unix

package work

import (
	"errors"
	"strings"
	"testing"
)

// couponWork is the work of the walk: it breaks a rule on purpose and asks to be connected.
var couponWork = attempt{
	folder: "price/coupon", order: "Grow the branch price/coupon: a Go function that takes the cents of a c…", project: oldShop,
	worker: map[string]string{
		"price/coupon/node.json": `{"address":"price/coupon","does":"Takes the cents of a coupon off a sum.","children":[],"imports":[]}`,
		"price/coupon/coupon.go": "package coupon\n\nimport \"example.invalid/shop/store\"\n\nvar _ store.Product\n\n// Apply subtracts couponCents from totalCents, ignoring negative coupons.\nfunc Apply(totalCents, couponCents int) int {\n\treturn max(0, totalCents-max(0, couponCents))\n}\n",
	},
	join: []string{"price/price.go Update Total to accept coupon cents and apply coupon.Apply to the taxed total.", "price/node.json Create the parent card and list coupon and all other direct children with cards."},
}

var couponBreaks = TreeFindings{{File: "price/coupon/coupon.go", Line: 3, Rule: "points sideways to store.", Fix: "Only the root may use store. Write what price/coupon needs in price/coupon."}}

// Accept asked the user to choose something first, which is right. What happened was told as
// "failed: Nothing was merged yet", which Activity and Logs show in red.
func TestAnAcceptThatAsksForAChoiceIsNoFailure(t *testing.T) {
	press := func(t *testing.T, h *Head) (error, string) {
		t.Helper()
		var told []Happening
		h.needs.Happened = func(n Happening) { told = append(told, n) }
		_, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil)
		if err == nil || len(told) != 1 || told[0].What != "merge" {
			t.Fatal(err, told)
		}
		return err, told[0].Text
	}
	waits := func(t *testing.T, h *Head) {
		t.Helper()
		err, told := press(t, h)
		if !errors.Is(err, ErrNotYet) || errors.Is(err, ErrConnectingAgain) || told != "has to wait: "+err.Error() || !strings.Contains(told, "Nothing was merged yet") {
			t.Errorf("told as a failure: %q", told)
		}
	}
	t.Run("whether to connect, with a finding", func(t *testing.T) {
		h, _ := couponWork.waits(t, couponBreaks, func(map[string]string) TreeFindings { return couponBreaks })
		waits(t, h)
	})
	t.Run("whether to connect", func(t *testing.T) {
		h, _ := couponWork.waits(t, nil, func(map[string]string) TreeFindings { return nil })
		waits(t, h)
	})
	t.Run("what the check found at the merge", func(t *testing.T) {
		h, _ := priceGrew(t)
		waits(t, h)
	})
	t.Run("that the project does not build with it", func(t *testing.T) {
		h, _ := finished(t, signedTotal)
		waits(t, h)
	})
	t.Run("but a refusal is one", func(t *testing.T) {
		h, r := couponWork.waits(t, nil, func(map[string]string) TreeFindings { return nil })
		if err := h.AnswerJoin("run", card(t, h).Decision, false); err != nil {
			t.Fatal(err)
		}
		r.files["other"], r.refs["main"] = with(oldShop, map[string]string{"price/coupon/coupon.go": "package coupon\n"}), "other"
		if err, told := press(t, h); errors.Is(err, ErrNotYet) || !strings.HasPrefix(told, "failed: ") {
			t.Errorf("a conflict is told as if nothing had gone wrong: %q", told)
		}
	})
}
