package marshal

import "testing"

func TestWorkerTestCommandDisplay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, tc := range []struct{ command, want string }{
		{"", ""},
		{"go test  --local", "go test  --local"},
		{`"` + home + `/test tools/vmtest" "--email-address=fixture address" --token=fixture-token`,
			`"~/test tools/vmtest" "--email-address=[redacted]" --token=[redacted]`},
		{"~/vmtest --paths=" + home + "/one:/opt/bin:" + home + "/two", "~/vmtest --paths=~/one:/opt/bin:~/two"},
		{"~/vmtest --path=" + home + "-other/bin", "~/vmtest --path=" + home + "-other/bin"},
		{`vmtest --token="invalid fixture"`, "[configured]"},
	} {
		if got := DisplayWorkerTestCommand(tc.command); got != tc.want {
			t.Errorf("DisplayWorkerTestCommand(%q) = %q, want %q", tc.command, got, tc.want)
		}
	}
}
