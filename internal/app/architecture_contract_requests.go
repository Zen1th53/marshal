package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ArchitectureRequest is one owner request from a contract-built browser
// review: exactly what the owner selected (by id, with the selected parts'
// full contract entries) and what they asked. Nothing in it is inferred.
type ArchitectureRequest struct {
	ID          string          `json:"request_id"`
	Type        string          `json:"request_type"` // comment or change
	Text        string          `json:"request"`
	Revision    json.Number     `json:"revision"`
	Source      json.RawMessage `json:"source_contract"`
	Anchor      json.RawMessage `json:"anchor"`
	Components  json.RawMessage `json:"components"`
	Connections json.RawMessage `json:"connections"`
	// Derived, when present, names code elements (package, file, declaration
	// or connection by repository path) inside the selected part, from a level
	// derived from code that the owner has not reviewed. It is answered only.
	Derived json.RawMessage `json:"derived,omitempty"`
	// About names the selected parts and connections as the page shows them.
	About []string `json:"about,omitempty"`
}

// Drafted reports a request from a page not built from a project contract:
// a proposed change comes back as the revised selected objects themselves.
func (r ArchitectureRequest) Drafted() bool {
	return len(r.Source) == 0 || string(r.Source) == "null"
}

// errDerivedChange refuses a contract change answered for a request about
// derived code: such a request never changes the architecture.
var errDerivedChange = errors.New("a request about derived code cannot change the architecture")

// ArchitectureAnswer is the Marshal's answer to an ArchitectureRequest. A
// proposed change is the pending project contract the Marshal submitted for
// it; the page reads that contract itself.
type ArchitectureAnswer struct {
	Status    string   `json:"status"` // answered, needs_clarification or proposed_change
	Reply     string   `json:"reply"`
	Questions []string `json:"questions"`
	Provider  string   `json:"provider"`
	Session   string   `json:"session_id"`
	// Components and Connections are, for a proposed change on a page not
	// built from a project contract, the complete revised selected objects.
	Components  []json.RawMessage `json:"components,omitempty"`
	Connections []json.RawMessage `json:"connections,omitempty"`
}

// ArchitectureExchange is one owner request on a review not built from a
// project contract, as the Marshal's own model turn handles it. Status is
// "sent" before the turn, then the answer's status or "failed".
type ArchitectureExchange struct {
	RequestID string
	Type      string // comment or change
	Text      string
	// About names the selected parts and connections, as the page shows them.
	About []string
	// Selection is the exact selection (anchor and selected objects) as JSON.
	Selection json.RawMessage
	Status    string
	Reply     string
	Error     string
}

// architectureExchangeFor reads the request, its exact selection and the
// selected objects' names from a feedback envelope.
func architectureExchangeFor(envelope json.RawMessage) ArchitectureExchange {
	var input struct {
		RequestID   string          `json:"request_id"`
		RequestType string          `json:"request_type"`
		Request     string          `json:"request"`
		Selection   json.RawMessage `json:"selection"`
		Display     struct {
			Components  json.RawMessage `json:"components"`
			Connections json.RawMessage `json:"connections"`
		} `json:"display"`
	}
	_ = json.Unmarshal(envelope, &input)
	exchange := ArchitectureExchange{RequestID: input.RequestID, Type: input.RequestType, Text: input.Request, Selection: input.Selection, Status: "sent"}
	shownNames, shownLabels := displayTexts(input.Display.Components, "name"), displayTexts(input.Display.Connections, "label")
	var selection architectureSelection
	if json.Unmarshal(input.Selection, &selection) == nil {
		for _, c := range selection.Components {
			id, _ := c["id"].(string)
			name, _ := c["name"].(string)
			if shown := shownNames[id]; shown != "" {
				name = shown
			}
			if name == "" {
				name = id
			}
			exchange.About = append(exchange.About, name)
		}
		for _, c := range selection.Connections {
			id, _ := c["id"].(string)
			label, _ := c["label"].(string)
			if shown := shownLabels[id]; shown != "" {
				label = shown
			}
			if label == "" {
				label = id
			}
			exchange.About = append(exchange.About, label)
		}
	}
	return exchange
}

// displayTexts reads the page's display text (field "name" or "label") by id.
// The page overlay lists entries as an array of objects with an id; a map
// keyed by id is read too.
func displayTexts(raw json.RawMessage, field string) map[string]string {
	texts := map[string]string{}
	var list []map[string]any
	if json.Unmarshal(raw, &list) == nil {
		for _, entry := range list {
			id, _ := entry["id"].(string)
			if text, _ := entry[field].(string); id != "" && text != "" {
				texts[id] = text
			}
		}
		return texts
	}
	var byID map[string]map[string]any
	if json.Unmarshal(raw, &byID) == nil {
		for id, entry := range byID {
			if text, _ := entry[field].(string); text != "" {
				texts[id] = text
			}
		}
	}
	return texts
}

// draftedChatFeedback hands a request on a page not built from a project
// contract to the live Marshal chat (issue #559): the chat reads the exact
// selection in its inbox and answers with marshal_architecture_request_answer,
// and that answer is what the page shows. A proposed change carries the
// revised selected objects; the rest of the architecture is kept as it is and
// a change outside the selection is refused.
func draftedChatFeedback(forward func(context.Context, ArchitectureRequest) (ArchitectureAnswer, error)) func(context.Context, json.RawMessage) (json.RawMessage, error) {
	return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		var envelope struct {
			RequestID    string          `json:"request_id"`
			RequestType  string          `json:"request_type"`
			Request      string          `json:"request"`
			Revision     json.Number     `json:"revision"`
			Architecture json.RawMessage `json:"architecture"`
			Selection    json.RawMessage `json:"selection"`
			Derived      json.RawMessage `json:"derived"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
		var selection struct {
			Anchor      json.RawMessage `json:"anchor"`
			Components  json.RawMessage `json:"components"`
			Connections json.RawMessage `json:"connections"`
		}
		if err := json.Unmarshal(envelope.Selection, &selection); err != nil {
			return nil, fmt.Errorf("invalid architecture selection: %w", err)
		}
		var derived json.RawMessage
		if len(envelope.Derived) > 0 && string(envelope.Derived) != "null" {
			derived = envelope.Derived
		}
		answer, err := forward(ctx, ArchitectureRequest{
			ID: envelope.RequestID, Type: envelope.RequestType, Text: envelope.Request, Revision: envelope.Revision,
			Anchor: selection.Anchor, Components: selection.Components, Connections: selection.Connections,
			Derived: derived, About: architectureExchangeFor(raw).About,
		})
		if err != nil {
			return nil, err
		}
		architecture := envelope.Architecture
		switch {
		case answer.Status != "proposed_change":
		case derived != nil:
			return nil, errDerivedChange
		case envelope.RequestType != "change":
			return nil, errors.New("The Marshal answered a comment with a change; a comment never changes the architecture. Send a change request to change it.")
		case len(answer.Components)+len(answer.Connections) == 0:
			return nil, errors.New("The Marshal proposed a change but sent no revised part or connection.")
		default:
			architecture, err = mergeArchitectureFeedback(envelope.Architecture, envelope.Selection, answer.Components, answer.Connections, nil)
			if err != nil {
				return nil, err
			}
		}
		if answer.Questions == nil {
			answer.Questions = []string{}
		}
		result, err := json.Marshal(map[string]any{
			"status": answer.Status, "reply": answer.Reply, "questions": answer.Questions,
			"architecture": architecture, "provider": answer.Provider, "session_id": answer.Session,
		})
		if err != nil {
			return nil, fmt.Errorf("the Marshal answer cannot be read: %w", err)
		}
		return result, nil
	}
}

// errNoNewerContract refuses a proposed change for which the Marshal did not
// submit a revised project contract first.
var errNoNewerContract = errors.New("The Marshal answered with a change but sent no revised project summary; it must submit the revision first.")

// contractFeedback forwards a request on a contract-built page to the live
// Marshal chat and turns its answer into a review result. A proposed change
// becomes the newest pending contract, drawn the same way; the review itself
// still refuses any change outside the owner's selection.
func contractFeedback(forward func(context.Context, ArchitectureRequest) (ArchitectureAnswer, error), pending func(context.Context) (*contractReviewSeed, error)) func(context.Context, json.RawMessage) (json.RawMessage, error) {
	return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		var envelope struct {
			RequestID    string          `json:"request_id"`
			RequestType  string          `json:"request_type"`
			Request      string          `json:"request"`
			Revision     json.Number     `json:"revision"`
			Architecture json.RawMessage `json:"architecture"`
			Selection    struct {
				Anchor      json.RawMessage `json:"anchor"`
				Components  json.RawMessage `json:"components"`
				Connections json.RawMessage `json:"connections"`
			} `json:"selection"`
			Derived json.RawMessage `json:"derived"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
		var graph struct {
			Source json.RawMessage `json:"source_contract"`
		}
		if err := json.Unmarshal(envelope.Architecture, &graph); err != nil || len(graph.Source) == 0 {
			return nil, errors.New("the page is not built from a project summary")
		}
		var derived json.RawMessage
		if len(envelope.Derived) > 0 && string(envelope.Derived) != "null" {
			derived = envelope.Derived
		}
		answer, err := forward(ctx, ArchitectureRequest{
			ID: envelope.RequestID, Type: envelope.RequestType, Text: envelope.Request, Revision: envelope.Revision,
			Source: graph.Source, Anchor: envelope.Selection.Anchor,
			Components: envelope.Selection.Components, Connections: envelope.Selection.Connections,
			// The Manual chat line names what the owner selected (issue #559).
			Derived: derived, About: architectureExchangeFor(raw).About,
		})
		if err != nil {
			return nil, err
		}
		if derived != nil && answer.Status == "proposed_change" {
			return nil, errDerivedChange
		}
		architecture := envelope.Architecture
		if answer.Status == "proposed_change" {
			seed, err := pending(ctx)
			if err != nil {
				return nil, err
			}
			var current contractReviewSource
			if err := json.Unmarshal(graph.Source, &current); err != nil {
				return nil, err
			}
			if seed == nil || seed.Source == current {
				return nil, errNoNewerContract
			}
			architecture = seed.Architecture
		}
		if answer.Questions == nil {
			answer.Questions = []string{}
		}
		result, err := json.Marshal(map[string]any{
			"status": answer.Status, "reply": answer.Reply, "questions": answer.Questions,
			"architecture": architecture, "provider": answer.Provider, "session_id": answer.Session,
		})
		if err != nil {
			return nil, fmt.Errorf("the Marshal answer cannot be read: %w", err)
		}
		return result, nil
	}
}
