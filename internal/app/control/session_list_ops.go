package control

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MoveQueued exchanges two consecutive waiting messages, in the order seen.
type MoveQueued struct {
	First, Second                 Ref
	FirstRevision, SecondRevision uint64
}

func (MoveQueued) sessionOperation() {}
func (MoveQueued) Name() string      { return "queue/move" }
func (o MoveQueued) Validate() error {
	if o.First == o.Second {
		return invalidOperation("choose two different waiting messages")
	}
	return firstError(validRefs(o.First, o.Second), validRevision(o.FirstRevision), validRevision(o.SecondRevision))
}

// LabelSession changes one local preference, leaving the provider's title alone.
type LabelSession struct {
	Pinned  *bool
	OwnName *string
}

func (LabelSession) sessionOperation() {}
func (LabelSession) Name() string      { return "session/label" }
func (o LabelSession) Validate() error {
	if (o.Pinned == nil) == (o.OwnName == nil) {
		return invalidOperation("choose pin or rename")
	}
	if o.OwnName != nil {
		name := *o.OwnName
		if strings.ContainsFunc(name, unicode.IsControl) || utf8.RuneCountInString(name) > 120 {
			return invalidOperation("use one line of at most 120 characters")
		}
		return validText(name)
	}
	return nil
}
