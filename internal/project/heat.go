package project

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/project/computer"
)

// HeatGuard is what the user chose about the warnings of heat. It limits no work.
// A zero is the usual value. From, Until and Over count only where the computer
// tells degrees of its processor, which macOS does not: see
// Computer.CelsiusKnown. Off counts everywhere.
type HeatGuard struct {
	Off   bool          // no warnings of heat, also not of cards and drives
	From  float64       // °C at which it warns
	Until float64       // °C below which the warning goes; less than From
	Over  time.Duration // the time over which the temperature is averaged, up to a minute
}

// UsualHeatGuard is the one of a user who chose nothing.
var UsualHeatGuard = HeatGuard(computer.Usual)

const heatKind, heatKey = "computer", "heat"

// HeatGuard returns what the user chose, with every value filled in. With an
// error it is the usual one.
func (h *Head) HeatGuard() (HeatGuard, error) {
	r, found, err := h.GetUser(heatKind, heatKey)
	if err != nil || !found {
		return UsualHeatGuard, err
	}
	var g HeatGuard
	if err := json.Unmarshal(r.Bytes, &g); err != nil {
		return UsualHeatGuard, fmt.Errorf("the choice about warnings of heat cannot be read: %w", err)
	}
	return HeatGuard(computer.Guard(g).Sound()), nil
}

// SaveHeatGuard saves what the user chose, for all projects. HeatGuard{} is back to
// the usual one. What makes no sense is refused with one sentence for the user.
func (h *Head) SaveHeatGuard(g HeatGuard) error {
	if err := computer.Guard(g).Check(); err != nil {
		return err
	}
	data, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return h.PutUser(Record{Kind: heatKind, Key: heatKey, Bytes: data})
}
