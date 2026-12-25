package conversation

import "encoding/json"

// CutOff is a conversation whose last message waits for the user's word, because Marshal
// itself ended before the reply did.
type CutOff struct {
	Conversation string
	Title        string // of the conversation
	Turn         string // for Head.SendAgain and Head.Leave
	// Who is whose reply was cut off where two models were asked: SeatLead, SeatSecond, or
	// empty for both, and always with one model.
	Who Seat
}

// CutOffs tells all of them, in the order of Conversations, so that the first screen of a
// window can name what was cut off. Of the turns that run now none is told. A window asks
// when it opens; NewsSettled says when one was decided about, in whichever window, and
// NewsStarted that the conversation went on. It opens only the last turn of each conversation.
func (h *Head) CutOffs() ([]CutOff, error) {
	all, err := h.book.List()
	if err != nil {
		return nil, err
	}
	var cuts []CutOff
	for _, one := range all {
		body, err := h.book.Last(one.ID)
		var t Turn
		if err != nil || json.Unmarshal(body, &t) != nil || !t.CutOff && !t.secondCutOff() {
			continue
		}
		c, err := h.Open(one.ID) // which knows what still counts
		if err != nil || len(c.Turns) == 0 {
			continue
		}
		if t = c.Turns[len(c.Turns)-1]; t.CutOff || t.secondCutOff() {
			cuts = append(cuts, CutOff{Conversation: one.ID, Title: one.Title, Turn: t.ID, Who: t.unanswered()})
		}
	}
	return cuts, nil
}
