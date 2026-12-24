package motion

// Level is how bright something is.
type Level int

const (
	Usual  Level = iota
	Quiet        // less than usual
	Bright       // more than usual
)

const (
	pass  = 17 // beats of 120 ms that the light takes over a word: about two seconds
	light = 3  // cells of a word that are lit at once
	flash = 3  // beats that a step stands out after its end
)

// Lit are the cells of a word of that width that the light is on, from and up to but
// without to. It comes in at the left and goes out at the right; on the way in and out,
// and for a word without cells, there may be none.
func Lit(beat, width int) (from, to int) {
	if width <= 0 || beat < 0 {
		return 0, 0
	}
	at := beat%pass*(width+light)/(pass-1) - light
	return min(max(at, 0), width), min(max(at+light, 0), width)
}

// Breath is how bright the sign of a running step is.
func Breath(beat int) Level {
	switch beat / 2 % 4 {
	case 1:
		return Bright
	case 3:
		return Quiet
	}
	return Usual
}

// JustEnded reports whether a step that ended at a beat still stands out.
func JustEnded(end, beat int) bool { return beat >= end && beat < end+flash }
