package steps

import "encoding/json"

// Step is one thing a worker did or wrote.
type Step struct {
	Kind  string
	ID    string `json:",omitempty"`
	Text  string `json:",omitempty"`
	State string `json:",omitempty"`
}

// What is kept at most of one worker. The oldest steps go first.
const (
	mostBytes = 256 << 10
	mostText  = 8 << 10
)

// Cut stands where older steps were left out.
const Cut = "cut"

// Pack joins the pieces of a text, keeps only the last state of each activity,
// and leaves out what is too much. text is the kind whose pieces are joined.
func Pack(all []Step, text string) []byte {
	var short []Step
	at := map[string]int{}
	for _, s := range all {
		last := len(short) - 1
		if s.Kind == text && last >= 0 && short[last].Kind == text {
			if len(short[last].Text) < mostText {
				short[last].Text += s.Text
			}
			continue
		}
		if s.ID != "" {
			if i, known := at[s.ID]; known {
				short[i] = s
				continue
			}
			at[s.ID] = len(short)
		}
		short = append(short, s)
	}
	size, from := 0, len(short)
	for from > 0 && size < mostBytes {
		from--
		size += len(short[from].Text) + len(short[from].ID) + 60
	}
	if from > 0 {
		short = append([]Step{{Kind: Cut}}, short[from:]...)
	}
	data, _ := json.Marshal(short) // only texts are in it
	return data
}

// Read reads what Pack has written.
func Read(data []byte) ([]Step, error) {
	var all []Step
	err := json.Unmarshal(data, &all)
	return all, err
}
