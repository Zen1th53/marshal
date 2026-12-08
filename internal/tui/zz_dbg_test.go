package tui

import (
	"fmt"
	"testing"
)

func TestZZDbg(t *testing.T) {
	v := boardVisual{}
	b := homeBusy()
	fmt.Printf("%q\n", v.homeTasks(b))
	fmt.Printf("%q\n", b.Lanes.Limits)
}
