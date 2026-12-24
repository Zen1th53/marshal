package answers

// Who answers a message.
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

func (n Name) whole() string {
	if n.Engine == "" || n.Model == "" {
		return n.Engine + n.Model
	}
	return n.Engine + " " + n.Model
}

// Labels are the words of the three buttons, the longest way first. The names of the
// engines alone are used only when they tell the two apart, else those of the models.
func Labels(lead, second Name) [][3]string {
	short := [2]string{lead.Engine, second.Engine}
	if short[0] == short[1] {
		short = [2]string{lead.Model, second.Model}
	}
	var ways [][3]string
	for _, two := range [][2]string{{lead.whole(), second.whole()}, short} {
		if two[0] != "" && two[1] != "" && two[0] != two[1] {
			ways = append(ways, [3]string{"Both", "Only " + two[0], "Only " + two[1]})
		}
	}
	return append(ways, [3]string{"Both", "Only the lead", "Only the second"}, [3]string{"Both", "Lead", "Second"}, [3]string{"Both", "1st", "2nd"})
}
