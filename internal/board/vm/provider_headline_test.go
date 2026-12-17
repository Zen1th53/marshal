package vm

import (
	"strings"
	"testing"
	"time"
)

// A provider's headline is its tightest window among the model groups
// Marshal would use for it; a spent group is named with its reset time even
// while another group has limit left; a provider out of limit reads "Limit
// reached" in the desktop headline and in the phone summary alike.
func TestProviderHeadlineTightestWindow(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	reset := time.Date(2026, 12, 12, 9, 32, 0, 0, time.UTC)
	agy := func() ProviderLimits {
		return ProviderLimits{Provider: "agy", Model: "gemini-4-neon-high", State: LimitUsable, Rows: []LimitRow{
			{Family: "Gemini", Window: "5h", PercentLeft: 80, ResetsAt: now.Add(2 * time.Hour)},
			{Family: "Gemini", Window: "weekly", PercentLeft: 69, ResetsAt: now.Add(72 * time.Hour)},
			{Family: "Claude and GPT", Window: "weekly", PercentLeft: 0, ResetsAt: reset, OtherModel: true},
			{Family: "Claude and GPT", Window: "5h", PercentLeft: 40, ResetsAt: now.Add(time.Hour), OtherModel: true},
		}}
	}

	// Gemini has limit left; Claude and GPT weekly is spent, and Marshal
	// would not use that group here.
	h := agy().Headline(now)
	if h.Limited || h.Row != 1 || h.PercentLeft != 69 {
		t.Fatalf("headline follows the tightest Gemini window: %+v", h)
	}
	if h.Words != "Gemini · 5h 80% · weekly 69% left" || h.Phone != "agy weekly 69% left" {
		t.Fatalf("words %q, phone %q", h.Words, h.Phone)
	}
	if len(h.Spent) != 1 || h.Spent[0].Row != 2 || h.Spent[0].Text != "Claude and GPT weekly spent, resets Dec 12 09:32" {
		t.Fatalf("the spent group is named with its reset time: %+v", h.Spent)
	}

	// The same reading when Marshal would use Claude and GPT: that group's
	// spent window is the tightest, so it is the headline.
	used := agy()
	used.Rows[2].OtherModel, used.Rows[3].OtherModel = false, false
	h = used.Headline(now)
	if !h.Limited || h.Row != 2 || h.Words != "Limit reached · resets at Dec 12 09:32" || h.Phone != "agy Limit reached" {
		t.Fatalf("a spent group Marshal would use is the headline: %+v", h)
	}

	// A window whose reset time has passed is no longer spent.
	past := agy()
	past.Rows[2].ResetsAt = now.Add(-time.Minute)
	if h = past.Headline(now); len(h.Spent) != 0 || h.Limited {
		t.Fatalf("a window that has reset is not spent: %+v", h)
	}

	// A provider fully out of limit: the desktop headline and the phone
	// summary use the same words, never "codex 0%".
	codex := ProviderLimits{Provider: "codex", State: LimitOut, Rows: []LimitRow{
		{Window: "5h", PercentLeft: 0, ResetsAt: now.Add(150 * time.Minute)},
		{Window: "weekly", PercentLeft: 0, ResetsAt: now.Add(48 * time.Hour)},
	}}
	h = codex.Headline(now)
	if !h.Limited || h.Words != "Limit reached · resets at 14:30" || h.Phone != "codex Limit reached" {
		t.Fatalf("out of limit: words %q, phone %q", h.Words, h.Phone)
	}
	if !strings.HasPrefix(h.Words, LimitReached) || !strings.HasSuffix(h.Phone, LimitReached) || strings.Contains(h.Phone, "0%") {
		t.Fatalf("desktop %q and phone %q do not share %q", h.Words, h.Phone, LimitReached)
	}
	if len(h.Spent) != 2 || h.Spent[0].Text != "5h spent, resets 14:30" || h.Spent[1].Text != "weekly spent, resets Dec 11 12:00" {
		t.Fatalf("spent windows: %+v", h.Spent)
	}

	// A provider's own cooldown with figures left still reads "Limit reached".
	cooling := ProviderLimits{Provider: "claude", State: LimitOut, Rows: []LimitRow{{Window: "5h", PercentLeft: 40, ResetsAt: now.Add(time.Hour)}}}
	if h = cooling.Headline(now); h.Words != LimitReached || h.Phone != "claude Limit reached" {
		t.Fatalf("cooldown: words %q, phone %q", h.Words, h.Phone)
	}

	// Nothing reported: the reason stands in, and the phone says "?".
	unknown := ProviderLimits{Provider: "claude", State: LimitUsable, Rows: []LimitRow{{PercentLeft: -1, Source: "not reported by the CLI"}}}
	if h = unknown.Headline(now); h.Row != -1 || h.Words != "not reported by the CLI" || h.Phone != "claude ?" {
		t.Fatalf("unknown: %+v", h)
	}
}
