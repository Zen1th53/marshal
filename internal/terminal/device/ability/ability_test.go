package ability

import "testing"

func TestOf(t *testing.T) {
	for name, c := range map[string]struct {
		env  map[string]string
		want Ability
	}{
		"nothing said":   {nil, Ability{}},
		"a common one":   {map[string]string{"TERM": "xterm-256color", "LANG": "en_US.UTF-8"}, Ability{}},
		"true colour":    {map[string]string{"TERM": "xterm", "COLORTERM": "truecolor"}, Ability{}},
		"kitty":          {map[string]string{"TERM": "xterm-kitty"}, Ability{}},
		"few colours":    {map[string]string{"TERM": "xterm", "LANG": "C"}, Ability{Few: true, Plain: true}},
		"the first says": {map[string]string{"LC_ALL": "C", "LANG": "de_DE.utf8"}, Ability{Plain: true}},
		"none, no move":  {map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1", "MARSHAL_REDUCED_MOTION": "1"}, Ability{None: true, Still: true}},
		"may move":       {map[string]string{"MARSHAL_REDUCED_MOTION": "0"}, Ability{}},
	} {
		if got := Of(func(key string) string { return c.env[key] }); got != c.want {
			t.Errorf("%s: %+v, not %+v", name, got, c.want)
		}
	}
}
