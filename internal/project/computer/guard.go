package computer

import (
	"errors"
	"time"
)

// Guard is what the user chose about the warnings of heat. Every zero is the usual
// value.
type Guard struct {
	Off   bool          // no warning of heat of any kind
	From  float64       // °C of the processor at which it warns
	Until float64       // °C below which the warning goes
	Over  time.Duration // the time over which the temperature is averaged
}

// Usual is the guard of somebody who chose nothing.
var Usual = Guard{From: 90, Until: 85, Over: 30 * time.Second}

const (
	coldest, hottest = 40, 110 // °C
	longestOver      = time.Minute
	lessThanUsual    = 5 // °C between From and Until when only From was chosen
)

// Check says in one sentence for the user what is wrong with a guard.
func (g Guard) Check() error {
	g = g.filled()
	switch {
	case !(g.From >= coldest && g.From <= hottest):
		return errors.New("Marshal can warn from 40 °C to 110 °C.")
	case !(g.Until < g.From && g.Until > 0):
		return errors.New("The warning has to go at a lower temperature than the one at which it comes.")
	case g.Over < time.Second || g.Over > longestOver:
		return errors.New("The temperature can be averaged over 1 to 60 seconds.")
	}
	return nil
}

func (g Guard) filled() Guard {
	if g.From == 0 {
		g.From = Usual.From
	}
	if g.Until == 0 {
		g.Until = min(Usual.Until, g.From-lessThanUsual)
	}
	if g.Over == 0 {
		g.Over = Usual.Over
	}
	return g
}

// Sound is the guard with all its values; what makes no sense is as usual.
func (g Guard) Sound() Guard {
	if g.Check() != nil {
		return Guard{Off: g.Off}.filled()
	}
	return g.filled()
}
