package trust

import (
	"encoding/json"
	"sync/atomic"
)

// Question belongs to this start alone. No request can choose the folder.
type Question struct {
	Folder   string
	Answers  chan<- bool
	answered atomic.Bool
}

func (q *Question) Frame(restarting bool) map[string]any {
	return map[string]any{"v": 1, "trustFolder": q.Folder, "restarting": restarting,
		"question": "Do you trust this folder?", "reason": "Programs that it names can run as soon as it is opened.",
		"yes": "Trust and open", "no": "Do not open"}
}

func (q *Question) Answer(body []byte) any {
	var choice struct{ Trust *bool }
	if json.Unmarshal(body, &choice) != nil || choice.Trust == nil || !q.answered.CompareAndSwap(false, true) {
		return map[string]string{"status": "refused", "text": "This question is no longer open."}
	}
	q.Answers <- *choice.Trust
	return map[string]string{"status": "done"}
}
