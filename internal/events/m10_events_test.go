package events

import "testing"

var marshalTypes = []EventType{
	EventTypeMarshalRecommended, EventTypeMarshalPlanApproved, EventTypeMarshalTaskDispatched, EventTypeMarshalUsageCharged,
	EventTypeMarshalTaskHandedIn, EventTypeMarshalTaskAccepted, EventTypeMarshalTaskReturned,
	EventTypeMarshalTaskReassigned, EventTypeMarshalPlanAmended, EventTypeMarshalEscalated,
	EventTypeMarshalTaskMerged, EventTypeMarshalTaskCancelled, EventTypeMarshalRunClosed, EventTypeMarshalVerifierRecorded,
}

func TestM10MarshalEventVocabulary(t *testing.T) {
	for _, kind := range marshalTypes {
		if err := (Event{Type: kind}).Validate(); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if err := (Event{Type: "marshal.unknown"}).Validate(); err != ErrEventTypeInvalid {
		t.Fatalf("unknown type: %v", err)
	}
}
