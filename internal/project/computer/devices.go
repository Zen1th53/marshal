package computer

import (
	"fmt"

	"github.com/Zen1th53/marshal/internal/project/computer/disks"
	"github.com/Zen1th53/marshal/internal/project/computer/drives"
	"github.com/Zen1th53/marshal/internal/project/computer/graphics"
	"github.com/Zen1th53/marshal/internal/project/computer/own"
)

// Devices is what there can be several of, or none.
type Devices struct {
	Disks    []disks.Disk
	Cards    []graphics.Card
	Drives   []drives.Drive
	Own      own.Memory // of Marshal and the programs that it started
	OwnKnown bool
}

const (
	hotCard, coolCard = 85, 80 // °C
	coolDrive         = 5      // °C below the drive's own limit
)

// found is a warning that holds now. key tells it from others of its kind.
type found struct {
	key string
	Warning
}

// ofDevices looks at each device by itself: one that has cooled down does not end the
// warning of another one. was tells which warnings held at the look before.
func (d Devices) ofDevices(was map[string]bool, off bool) (all []found) {
	add := func(holds func(was bool) bool, key string, w Warning) {
		if holds(was[key]) {
			all = append(all, found{key, w})
		}
	}
	above := func(now, from, until float64) func(bool) bool {
		return func(was bool) bool { return !off && (now > from || was && now >= until) }
	}
	for i, c := range d.Cards {
		if c.CelsiusKnown {
			add(above(c.Celsius, hotCard, coolCard), fmt.Sprint(Graphics, i, c.Name),
				Warning{Kind: Graphics, Reason: "The graphics card is hot", Name: c.Name, Reading: degreesText(c.Celsius),
					Advice: "Let what uses it finish before you start more"})
		}
	}
	for _, one := range d.Drives {
		add(above(one.Celsius, one.Hot, one.Hot-coolDrive), Drive+one.Key,
			Warning{Kind: Drive, Reason: "A drive is hot", Name: one.Name, Reading: degreesText(one.Celsius),
				Advice: "Consider fewer workers until it cools"})
	}
	for _, one := range d.Disks {
		reason := "The system disk is almost full"
		switch {
		case one.Project: // that is the rule Disk
			continue
		case one.System:
		case one.GoCache:
			reason = "The disk with Go's saved builds is almost full"
		default: // the user can see it, and Marshal fills nothing there
			continue
		}
		add(func(was bool) bool { return short(one.Free, one.Total, lowDisk, lowDiskShare, was) }, OtherDisk+one.Place,
			Warning{Kind: OtherDisk, Reason: reason, Name: one.Place, Reading: size(one.Free) + " of " + size(one.Total) + " free",
				Advice: "Remove what you do not need before you start more work"})
	}
	return all
}

func degreesText(c float64) string { return fmt.Sprintf("%.0f °C", c) }
