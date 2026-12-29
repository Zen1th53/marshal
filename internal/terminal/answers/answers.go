package answers

// Who answers a message. Both is the lead with the adviser: the second advises it.
type Who string

const (
	Both   Who = "" // also when only one model is chosen
	Lead   Who = "lead"
	Second Who = "second"
)

// Way is one choice for a message: who answers it and whether the two discuss it first.
type Way struct {
	Who     Who
	Discuss bool // with Both
}

// All are the choices in the order of their buttons.
var All = [4]Way{{Who: Both}, {Who: Both, Discuss: true}, {Who: Lead}, {Who: Second}}

// Asks tells which of the two are to answer.
func (w Who) Asks() (lead, second bool) { return w != Second, w != Lead }

// At is the place of a choice among the buttons.
func At(who Who, discuss bool) int {
	for i, one := range All {
		if one == (Way{who, discuss && who == Both}) {
			return i
		}
	}
	return 0
}

// Name is how one of the two is called.
type Name struct{ Engine, Model string }

// Labels prefer model names. Roles distinguish identical or unknown names.
func Labels(lead, second Name) [][4]string {
	const with, discuss = "with the adviser", "discuss with the adviser"
	var ways [][4]string
	if lead.Model != "" && second.Model != "" && lead.Model != second.Model {
		ways = append(ways, [4]string{with, discuss, "only " + lead.Model, "only " + second.Model})
	}
	return append(ways, [4]string{with, discuss, "only the lead", "only the second"}, [4]string{"adviser", "discuss", "lead", "second"}, [4]string{"adviser", "discuss", "1st", "2nd"}, [4]string{"adv.", "disc", "1st", "2nd"})
}
