package crash

import "testing"

func TestWhatIsACrash(t *testing.T) {
	const own = "github.com/Zen1th53/marshal/internal/web.draw(0x1)\n\t/x/web.go:3\n"
	for trace, want := range map[string]string{
		"": "",
		"SIGQUIT: quit\nPC=0x1\n\ngoroutine 1 [running]:\n" + own:                         "",
		"goroutine 7 [running]:\ninternal/runtime/maps.fatal({0x1, 0x2})\n\t/x:1\n" + own: "fatal.concurrent_map",
		"panic: runtime error: index out of range [3]\n\ngoroutine 1 [running]:\n" + own:  "runtime.index_out_of_range",
	} {
		class, stack, ok := parse(trace)
		if class != want || ok != (want != "") || ok && len(stack) != 1 {
			t.Errorf("%q: class %q, stack %v, %v", trace, class, stack, ok)
		}
	}
}
