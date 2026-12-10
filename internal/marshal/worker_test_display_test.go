package marshal

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestWorkerTestCommandDisplay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct{ command, want string }{
		{"", ""},
		{"go test  --local", "go test  --local"},
		{"tool someone@example.test", "tool <email>"},
		{`"` + home + `/test tools/vmtest" "--email-address=fixture address" --token=fixture-token`,
			`"~/test tools/vmtest" "--email-address=[redacted]" --token=[redacted]`},
		{"~/vmtest --paths=" + home + "/one:/opt/bin:" + home + "/two", "~/vmtest --paths=~/one:/opt/bin:~/two"},
		{"~/vmtest --path=" + home + "-other/bin", "~/vmtest --path=" + home + "-other/bin"},
		{`vmtest --token="invalid fixture"`, "[configured]"},
		{"tool --token VALUE --email bob@x.org", "tool --token [redacted] --email [redacted]"},
	} {
		if got := DisplayWorkerTestCommand(tc.command); got != tc.want {
			t.Errorf("DisplayWorkerTestCommand(%q) = %q, want %q", tc.command, got, tc.want)
		}
	}
}

func TestWorkerReplyDisplay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	command := "tool " + home + "/bin --email=fixture-address --token=fixture-value someone@example.test"
	want := DisplayWorkerTestCommand(command)
	for _, tc := range []struct{ reply, want string }{
		{"I couldn't run `" + command + "`.\nThe file is unchanged.", "I couldn't run `" + want + "`.\nThe file is unchanged."},
		{"Denied: tool --token=\"fixture value\" \"" + home + "/with space\"", "Denied: tool --token=[redacted] \"~/with space\""},
		{"Denied: tool --config=\"" + home + "/with space\"", "Denied: tool --config=\"~/with space\""},
		{"Denied: \"" + home + "/bin --token=fixture-value\"", "Denied: \"~/bin --token=[redacted]\""},
		{"Denied: (tool --email=fixture-address " + home + "/bin)", "Denied: (tool --email=[redacted] ~/bin)"},
		{"The file is unchanged.", "The file is unchanged."},
	} {
		if got := redaction.Private(tc.reply); got != tc.want {
			t.Errorf("Private(%q) = %q, want %q", tc.reply, got, tc.want)
		}
	}
}
