package architecturereview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

// MaxRequestCharacters is the longest request text the page sends, counted in
// characters (Unicode code points), as the page's live count shows it.
const MaxRequestCharacters = 5000

// ErrNotAnswered reports that the chat did not send an answer to the review.
var ErrNotAnswered = errors.New("The Marshal did not answer this request.")

// RequestControl binds the terminal card's actions to a request in this review.
type RequestControl struct {
	ID, Status, Text, Language             string
	Withdraw, Retry, BlocksAccept, Reopens bool
}

func openFeedback(entry map[string]any) bool {
	return entry != nil && entry["resolved"] != true
}

func activeFeedback(entry map[string]any) bool {
	return openFeedback(entry) && (entry["status"] == "queued" || entry["status"] == "running")
}

func feedbackBlocksAccept(entry map[string]any, manual bool) bool {
	return !manual && openFeedback(entry) && entry["derived"] == nil
}

func (r *Review) requestError(key string) error {
	language, _ := r.state["language"].(string)
	return errors.New(RequestUIStrings(language)[key])
}

func canRetry(entry map[string]any) bool {
	return entry != nil && entry["superseded_by"] == nil && (openFeedback(entry) || entry["withdrawn"] == true)
}

func (r *Review) cancelRequest(id string) {
	if cancel := r.requests[id]; cancel != nil {
		delete(r.requests, id)
		cancel()
	}
}

// RequestControl returns the running request first, then the latest open one.
func (r *Review) RequestControl() RequestControl {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.config.ReadOnly {
		return RequestControl{}
	}
	var active, open, withdrawn map[string]any
	control := RequestControl{}
	manual := r.manual()
	for _, value := range r.state["comments"].([]any) {
		entry := value.(map[string]any)
		switch {
		case activeFeedback(entry):
			active = entry
		case openFeedback(entry):
			open = entry
		case canRetry(entry):
			withdrawn = entry
		}
		control.BlocksAccept = control.BlocksAccept || feedbackBlocksAccept(entry, manual)
	}
	entry := active
	if entry == nil {
		entry = open
	}
	if entry == nil {
		entry = withdrawn
	}
	if entry == nil {
		return control
	}
	control.ID, _ = entry["id"].(string)
	control.Status, _ = entry["status"].(string)
	control.Text, _ = entry["comment"].(string)
	control.Language, _ = r.state["language"].(string)
	if entry["withdrawn"] == true {
		control.Status = "withdrawn"
	}
	control.Withdraw = openFeedback(entry)
	control.Retry = r.config.Feedback != nil && canRetry(entry)
	control.Reopens = r.state["approved"] == true && entry["derived"] == nil && entry["request_type"] != "comment"
	return control
}

// ActOnRequest applies the same action and revision checks as the review page.
func (r *Review) ActOnRequest(ctx context.Context, action, id string) error {
	if action != "withdraw" && action != "retry" {
		return errors.New("unsupported feedback action")
	}
	r.mu.Lock()
	q := map[string]any{"protocol_version": Version, "action": action, "request_id": id}
	for _, key := range []string{"revision", "digest", "ui_digest", "language"} {
		q[key] = r.state[key]
	}
	r.mu.Unlock()
	if action == "withdraw" {
		q["reason"] = "Owner withdrew the request on the Board"
	}
	raw, err := canonicalJSON(q)
	if err != nil {
		return err
	}
	_, err = r.Apply(ctx, raw)
	return err
}

func (r *Review) retryRequest(next map[string]any, id string) (json.RawMessage, error) {
	if !requestIDPattern.MatchString(id) {
		return nil, r.requestError("request_already_closed")
	}
	previous := findEntry(next, id)
	if !canRetry(previous) {
		return nil, r.requestError("request_retry_stale")
	}
	for _, value := range next["comments"].([]any) {
		child := value.(map[string]any)
		if child["followup_to"] == id && child["superseded_by"] == nil {
			return nil, r.requestError("request_retry_latest")
		}
	}
	raw, err := readPrivate(filepath.Join(r.config.StateDir, "requests", id+".json"))
	if err != nil {
		return nil, r.requestError("request_retry_stale")
	}
	envelope, err := decodeObject(raw)
	if err != nil || envelope["request_id"] != id {
		return nil, r.requestError("request_retry_stale")
	}
	storedTarget, _ := previous["target"].(map[string]any)
	target, err := bindTarget(r.layouts, storedTarget)
	architecture := next["architecture"].(map[string]any)
	if err != nil || !equalJSON(envelope["selection"], selectionFor(architecture, r.layouts, target)) {
		return nil, r.requestError("request_retry_stale")
	}
	entry := map[string]any{"retry_of": id, "revision": next["revision"], "digest": next["digest"], "target": target}
	for _, key := range []string{"request_type", "comment", "followup_to", "derived"} {
		if value, ok := previous[key]; ok {
			entry[key] = value
		}
	}
	envelope["revision"], envelope["digest"], envelope["architecture"] = next["revision"], next["digest"], architecture
	envelope["language"] = next["language"]
	envelope["ui_digest"] = next["ui_digest"]
	envelope["display"] = displayFor(next["ui"].(map[string]any))
	return r.queueRequest(next, entry, envelope, previous)
}
