package tui

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The page has a button for everything, so its sentences name none of the
// terminal's keys or typed commands. A sentence is written once, for the
// terminal, and is put into the words of the page here.

var webWordPairs = strings.NewReplacer(
	"Retry Marshal chat with Enter · ", "",
	"Close it and type /view chat closed to continue the conversation here, or type /view chat new to begin a new one", "Close it and try again, or begin a new conversation",
	"Press Enter to try again, or type /view chat new to begin a new one", "Try again, or begin a new conversation",
	" Close it, type /view chat closed, then /sessions earlier again.", " Close it, then open this conversation again.",
	"The Marshal chat ended: type /marshal chat on the Board to start it again.", "The Marshal's conversation ended. Try again to go on with it.",
	" with /marshal model claude or /marshal model codex (Ctrl+K → Change the Marshal)", " as your Marshal",
	" with /marshal model claude, codex or agy (Ctrl+K → Change the Marshal)", " in Settings",
	" with /marshal model", " as your Marshal",
	manualNextStep, "the next step is yours",
	" /view chat pending shows it.", "",
	" /view chat pending shows them.", "",
	" in /marshal settings", " in Settings",
	"/marshal settings to add one", "add one in Settings",
)

// webWords is text in the words of the page.
func webWords(text string) string { return webWordPairs.Replace(text) }

// Lines of Activity and of the Marshal's steps are kept as the terminal wrote
// them, with its own names for what happened and its typed commands.
var (
	webRunLine      = regexp.MustCompile(`^Run [a-z_]+: `)
	webSaidLine     = regexp.MustCompile(`^From the web: a message to the Marshal \(([a-z]+)\)\.$`)
	webStepLine     = regexp.MustCompile(`^From the web: a Manual step said in the chat \(([a-z]+)\)\.$`)
	webPressLine    = regexp.MustCompile(`^From the web: `)
	webApprovalLine = regexp.MustCompile(`^Approval ([a-z_]+): `)
	webOwnerLine    = regexp.MustCompile(`^The owner (?:started|gave) /marshal ([^\n]+?) (?:on the Web Board|on the Board|in the chat)(; it failed)?(?:\.$|: ?)`)
	webTypedAside   = regexp.MustCompile(` \([^()\n]*\b(?:type|say|use) /marshal [^()\n]+\)`)
	webTypedOr      = regexp.MustCompile(`,? or (?:type|use) /marshal [^().;:,\n]+? (?:on the Board|in this chat)`)
	webLocalAccount = regexp.MustCompile(` by local-uid:\d+\b`)
	webTypedAlone   = regexp.MustCompile(` · type /marshal [^\n]+$`)
	webOpenArch     = ": press a on the Board to open Architecture, then select Accept in the Web Board."
)

// webClosedLine is the end of a run as the terminal writes it: "run closed · to
// main 3d3c84f · final check not run".
var webClosedLine = regexp.MustCompile(`^run closed(?: · to (\S+))?(?: (?:· )?([0-9a-f]{7,40})\b)?`)

func webClosedWords(text string) string {
	m := webClosedLine.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	rest := text[len(m[0]):]
	if rest != "" && !strings.HasPrefix(rest, " · ") {
		return text
	}
	out := "The run is finished"
	if m[1] != "" {
		out += ", and its work is on " + m[1]
	}
	if m[2] != "" {
		out += " (commit " + m[2] + ")"
	}
	if rest == "" {
		return out + "."
	}
	return out + strings.Replace(rest, " · previous tip ", " · the commit before it was ", 1)
}

// webEventWords is one such line in plain words, without a key or a command.
func webEventWords(text string) string {
	// The account of this computer is the owner.
	text = webLocalAccount.ReplaceAllString(text, " by you")
	text = webClosedWords(webWords(text))
	text = webSaidLine.ReplaceAllString(text, "You wrote to the Marshal ($1).")
	text = webStepLine.ReplaceAllString(text, "You gave a step in the conversation ($1).")
	text = webPressLine.ReplaceAllString(text, "You pressed ")
	text = strings.ReplaceAll(text, " on the owner's command.", " on your command.")
	text = webRunLine.ReplaceAllString(text, "")
	text = webApprovalLine.ReplaceAllStringFunc(text, func(line string) string { return strings.ReplaceAll(line, "_", " ") })
	if m := webOwnerLine.FindStringSubmatchIndex(text); m != nil {
		what, rest := strings.Replace(text[m[2]:m[3]], "accept-unreviewed", "accept without a review", 1), strings.TrimSpace(text[m[1]:])
		text = "You started: " + what
		if m[4] >= 0 {
			text += ". It failed"
		}
		text += "."
		if rest != "" {
			text = strings.TrimSuffix(text, ".") + ": " + rest
		}
	}
	for _, note := range []string{manualChatOnlyNote, manualCheckFormNote} { // for the Marshal to read
		text = strings.ReplaceAll(text, note, "")
	}
	text = strings.ReplaceAll(text, webOpenArch, ". Open Architecture and accept it there.")
	text = webTypedAside.ReplaceAllString(text, "")
	text = webTypedOr.ReplaceAllString(text, "")
	return webTypedAlone.ReplaceAllString(text, "")
}

// webEvents words b's Activity and steps for the page. The rows are copied: the
// terminal shows the same ones.
func webEvents(b *vm.Board) {
	b.Activity, b.Steps.Items = slices.Clone(b.Activity), slices.Clone(b.Steps.Items)
	for i := range b.Activity {
		b.Activity[i].Text, b.Activity[i].Detail = webEventWords(b.Activity[i].Text), webEventWords(b.Activity[i].Detail)
	}
	for i := range b.Steps.Items {
		b.Steps.Items[i].Text = webEventWords(b.Steps.Items[i].Text)
	}
}

// webGuaranteeWords is what a run can count on (marshal.Readiness.Guarantee) in
// plain words.
var webGuaranteeWords = strings.NewReplacer(
	"Independent hand-in review is required.", "Another engine reviews each result.",
	"Review is Off: hand-ins will not get independent review.", "Results are not reviewed: Review is off.",
	"Design review is Off.", "The design is not reviewed.",
	"Checks-only delivery: executable checks run; no independent final model check or verified-delivery receipt.", "Before delivery only your own checks run, no engine looks at the whole result.",
	"Final check is unavailable; closure will wait for a qualified provider. Sign in to one before dispatch.", "The final check has no engine yet, and a run waits for it at its end. Sign in to one more engine.",
	"A qualified provider independently checks the integrated result in a fresh session; native model identity and commit binding are required.", "Before delivery an engine that did not build it checks the whole result once more.",
)

func webChecks(b *vm.Board) {
	b.Ready.Checks = slices.Clone(b.Ready.Checks)
	for i := range b.Ready.Checks {
		c := &b.Ready.Checks[i]
		if c.Label == "Guarantee" {
			c.Label, c.Text = "Checking", webGuaranteeWords.Replace(c.Text)
			continue
		}
		c.Text, c.Hint = webWords(c.Text), webWords(c.Hint)
	}
}
