package marshal

import "time"

// Ceiling and Budget are the ceilings older projects stored in their settings
// and runs. Marshal has no budget: nothing reads these values to stop, pause
// or show anything, and nothing can set them. They stay as decode-only fields
// so an old project still opens and its saved approvals keep their digest.
type Ceiling struct {
	Task int64
	Plan int64
}

// Budget is the legacy stored shape described at Ceiling. It is ignored.
type Budget struct {
	Tokens   Ceiling
	WallTime Ceiling
	Money    Ceiling
}

// Amount distinguishes an unknown charge from a known zero charge.
type Amount struct {
	Value int64
	Known bool
}

// Charge records consumed tokens, elapsed wall time, and money. It is a usage
// record for the completion report; no limit is checked against it.
type Charge struct {
	Tokens   Amount
	WallTime time.Duration
	Money    Amount
}
