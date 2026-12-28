package answers

// Who answers a message. Both is the lead with the adviser: the second advises it.
type Who string

const (
	Both   Who = "" // also when only one model is chosen
	Lead   Who = "lead"
	Second Who = "second"
)

// All are the choices in the order of their buttons.
var All = [3]Who{Both, Lead, Second}

// Asks tells which of the two are to answer.
func (w Who) Asks() (lead, second bool) { return w != Second, w != Lead }

// At is the place of a choice among the buttons.
func (w Who) At() int {
	for i, one := range All {
		if one == w {
			return i
		}
	}
	return 0
}

// Name is how one of the two is called.
type Name struct{ Engine, Model string }

// Labels prefer model names. Roles distinguish identical or unknown names.
func Labels(lead, second Name) [][3]string {
	var ways [][3]string
	if lead.Model != "" && second.Model != "" && lead.Model != second.Model {
		ways = append(ways, [3]string{"with the adviser", "only " + lead.Model, "only " + second.Model})
	}
	return append(ways, [3]string{"with the adviser", "only the lead", "only the second"}, [3]string{"adviser", "lead", "second"}, [3]string{"adviser", "1st", "2nd"}, [3]string{"adv.", "1st", "2nd"})
}
