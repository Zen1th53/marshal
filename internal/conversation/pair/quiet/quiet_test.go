package quiet

import "testing"

func TestLeast(t *testing.T) {
	for _, c := range []struct {
		what, want string
		modes      []Mode
	}{
		{"asking is not reading, and planning is", "plan", []Mode{
			{"default", "Manual", "Always ask before making changes"},
			{"acceptEdits", "Accept edits", "Automatically accept all file edits"},
			{"plan", "Plan", "Create a plan before making changes"},
			{"auto", "Auto", "Claude handles permission decisions"},
			{"bypassPermissions", "Bypass permissions", "Accepts all permissions"}}},
		{"a user's own profile does not count", "read-only", []Mode{
			{"permission-profile:plan-b", "plan-b", ""},
			{"workspace-write", "Workspace access", "Edit workspace files; ask before writing outside the workspace or accessing the network."},
			{"read-only", "Read-only", "Requires approval to edit files and access the internet."},
			{"agent", "Auto review", "Only ask for actions detected as potentially unsafe"},
			{"agent-full-access", "Full access", "Unrestricted access to the internet and any file on your computer"}}},
		{"no descriptions", "plan", []Mode{{"default", "Default", ""}, {"accept-edits", "Accept edits", ""}, {"auto", "Auto", ""}, {"plan", "Plan", ""}}},
		{"only the description tells", "ask", []Mode{{"code", "Code", "Writes files"}, {"ask", "Ask", "Read-only: answers questions"}}},
		{"the description says otherwise", "", []Mode{{"plan", "Plan", "Plans, then changes files without asking"}}},
		{"nothing of the kind", "", []Mode{{"default", "Default", "Asks before each change"}, {"yolo", "Yolo", ""}}},
		{"no modes", "", nil},
	} {
		if got, ok := Least(c.modes); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q %v", c.what, got, ok)
		}
	}
}
