package control

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestSessionOperationsAreRefusedWhenMalformed(t *testing.T) {
	long := strings.Repeat("a", MaxSessionText+1)
	// At least one refusal for each operation that has a payload.
	refused := []SessionOperation{
		MoveQueued{}, LabelSession{},
		ReadJournal{Limit: MaxSessionPage + 1},
		ReadJournal{Before: 4, After: JournalCursor{HostEpoch: "e", Seq: 2}},
		EditQueued{Message: "m", Text: "no revision"},
		EditQueued{Message: "m", Revision: 1, Text: " \n"},
		EditQueued{Message: "m", Revision: 1, Text: long},
		RemoveQueued{Message: "m"},
		SendQueuedNow{Revision: 1},
		MessageArrived{},
		SendMessageAgain{Message: "m", NewID: "m"},
		SendMessageAgain{Message: "m"},
		ContinueQueue{}, ContinueQueue{Held: []Ref{""}},
		ChooseModel{}, ChooseLevel{}, ChooseMode{},
		RunProviderCommand{Arguments: "x"},
		RunProviderCommand{Command: "compact", Arguments: long},
		StopTurn{},
		AddToTurn{Turn: "t", Message: "m"},
		AddToTurn{Message: "m", Text: "which turn"},
		NoteOrder{Text: "said when"},
		NoteOrder{Said: time.Now(), Text: " "},
		FindFiles{Limit: -1},
		PutAttachment{FileName: "a.png", MediaType: "image/png"},
		PutAttachment{FileName: "../a.png", MediaType: "image/png", Data: []byte("x")},
		PutAttachment{FileName: "a.png", Data: []byte("x")},
		PutAttachment{FileName: "a.png", MediaType: "image/png", Data: make([]byte, MaxAttachmentBytes+1)},
		ListSessions{Limit: -1},
		NewSession{Provider: "/usr/bin/tool"},
		RewindSession{},
		ReadWorkerOutput{Worker: "w"},
		OwnerCommand{Client: "c"},
		OwnerCommand{Client: "c", Command: "run", Input: json.RawMessage(`{`)},
		OwnerCommand{Client: "c", Command: "run", Revision: -1},
		AnswerCodexCard{Card: "c", Candidate: "b"},
		BeginSignIn{Client: "c"},
		EndSignIn{Client: "c"},
		ClientJoined{Client: "c"},
		ClientLeft{},
		AnswerPermission{},
	}
	covered := map[string]bool{ListPermissions{}.Name(): true, ReadOutput{}.Name(): true, ListQueue{}.Name(): true, ReadFacts{}.Name(): true, ResumeSession{}.Name(): true, CopySession{}.Name(): true, EndSession{}.Name(): true}
	for _, op := range refused {
		covered[op.Name()] = true
		if err := (SessionCommand{RequestID: "r", Session: "s", Operation: op}).Validate(); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s accepted %+.80v: %v", op.Name(), op, err)
		}
	}
	for _, name := range SessionOperationNames() {
		if !covered[name] {
			t.Errorf("%s has no refusal in this test", name)
		}
	}
}

func TestSessionCommandNeedsItsRequestAndConversation(t *testing.T) {
	for _, c := range []SessionCommand{
		{},
		{Session: "s", Operation: StopTurn{Turn: "t"}},
		{RequestID: "r", Operation: StopTurn{Turn: "t"}},
		{RequestID: "a\nb", Session: "s", Operation: StopTurn{Turn: "t"}},
		{Session: "/tmp/s", Operation: ReadFacts{}},
		{RequestID: "r", Session: "s", Operation: &StopTurn{Turn: "t"}},
	} {
		if err := c.Validate(); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("accepted %+v: %v", c, err)
		}
	}
	for _, c := range []SessionCommand{
		{RequestID: "r", Session: "s", Operation: StopTurn{Turn: "t"}},
		{Session: "s", Operation: ReadFacts{}},
		{Operation: ListSessions{}},
	} {
		if err := c.Validate(); err != nil {
			t.Errorf("refused %+v: %v", c, err)
		}
	}
}

func TestDecodeSessionOperationIsStrict(t *testing.T) {
	for name, payload := range map[string]string{
		"shell":        `{}`,
		"":             `{}`,
		"turn/stop":    `{"Turn":"t","Force":true}`,
		"queue/remove": `{"Message":7}`,
		"queue/list":   `{} {}`,
	} {
		if op, err := DecodeSessionOperation(name, []byte(payload)); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q %s: %+v %v", name, payload, op, err)
		}
	}
}

func TestSessionRefsAndPathsDiscloseNothing(t *testing.T) {
	for _, s := range []Ref{"", " a", "a\x00", "/Users/someone/x", "~/x", `C:\x`, "someone@example.com", "ghp_" + Ref(strings.Repeat("a1B2", 9)), Ref(strings.Repeat("a", 201))} {
		if s.Valid() {
			t.Errorf("reference %q accepted", s)
		}
	}
	for _, s := range []Ref{"claude-model-5[1m]", "vendor/model", "0f8fad5b-d9cb-469f-a165-70867728950e", "9f86d081884c7d659a2feaa0c55ad015", "som…@example.com", "Orchestrator (Carbon)"} {
		if !s.Valid() {
			t.Errorf("reference %q refused", s)
		}
	}
	for _, p := range []ProjectPath{"", ".", "..", "../x", "a/../../x", "/etc/hosts", "a//b"} {
		if p.Valid() {
			t.Errorf("path %q accepted", p)
		}
	}
	if !ProjectPath("internal/app/a b.go").Valid() {
		t.Error("an ordinary project path was refused")
	}
}

// Unknown must survive the socket: it is neither zero nor "none".
func TestUnknownFactsStayUnknown(t *testing.T) {
	zero, no := int64(0), false
	for name, facts := range map[string]SessionFacts{
		"unknown":  {},
		"known":    {SignedIn: &no, Commands: []ProviderCommand{}, Helpers: []SessionHelper{}, Context: &ContextReading{Used: &zero}, Can: Abilities{Stop: &no}},
		"half":     {Context: &ContextReading{Size: &zero}, Model: Choices{Options: []Choice{}}},
		"no tools": {ToolServers: []ToolServer{}, Todo: []PlanStep{}},
	} {
		data, err := json.Marshal(SessionReply{Facts: &facts})
		if err != nil {
			t.Fatal(err)
		}
		var got SessionReply
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*got.Facts, facts) {
			t.Errorf("%s changed on the way:\n%+v\n%+v", name, facts, *got.Facts)
		}
	}
}

func TestReceiptHasNoPrivateSessionResult(t *testing.T) {
	data, err := json.Marshal(Receipt{RequestID: "r", State: Completed, Session: &SessionOutcome{Reply: SessionReply{Command: &OwnerCommandResult{Text: "private words"}}, Err: errors.New("private words")}})
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "Session") {
		t.Fatalf("%s %v", data, err)
	}
}
