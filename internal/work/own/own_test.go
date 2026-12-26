package own

import (
	"reflect"
	"testing"
)

func TestLost(t *testing.T) {
	user := []File{
		{Path: "a.go", Added: []Line{{3, "\treturn mine"}, {4, "}"}, {5, "moved"}, {6, "indented"}}},
		{Path: "old.go", Added: []Line{{1, "in a renamed file"}}},
		{Path: "pic.png", Binary: true},
	}
	worker := []File{
		{Path: "a.go", Gone: []Line{{2, "not the user's change"}, {3, "\treturn mine"}, {4, "}"}, {5, "moved"}, {6, "indented"}},
			Added: []Line{{3, "\treturn task"}, {9, "moved"}, {6, "\t\tindented"}}},
		{Path: "new.go", Was: "old.go", Gone: []Line{{1, "in a renamed file"}}},
		{Path: "pic.png", Binary: true},
		{Path: "b.go", Gone: []Line{{1, "a file that the user left alone"}}},
	}
	want := []Missing{{"a.go", []string{"return mine"}}, {"old.go", []string{"in a renamed file"}}, {Path: "pic.png"}}
	if got := Lost(user, worker); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}
