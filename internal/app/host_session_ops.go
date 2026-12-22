package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// sessionOperationHandler carries out one operation. The owner's authority and
// the form of the command are already checked, and an operation that is not
// repeatable is started once for each request ID.
//
// That promise ends with the host. A handler whose effect outlives it uses
// c.RequestID as the ID of the effect, so that a request repeated after a
// restart finds it.
//
// It fills in only the result of its operation. An error should wrap one of the
// errors in package model, which tells the client what kind of refusal it is.
type sessionOperationHandler func(ctx context.Context, h *ExecutionHost, c control.SessionCommand) (control.SessionReply, error)

var sessionOperationHandlers = struct {
	sync.RWMutex
	byName map[string]sessionOperationHandler
}{byName: map[string]sessionOperationHandler{}}

// registerSessionOperation connects an operation to the code that carries it
// out. Each file calls it from init for the operations it owns.
func registerSessionOperation[T control.SessionOperation](handle func(context.Context, *ExecutionHost, control.SessionCommand, T) (control.SessionReply, error)) {
	var op T
	name := op.Name()
	sessionOperationHandlers.Lock()
	defer sessionOperationHandlers.Unlock()
	if _, exists := sessionOperationHandlers.byName[name]; exists {
		panic("session operation has two handlers: " + name)
	}
	sessionOperationHandlers.byName[name] = func(ctx context.Context, h *ExecutionHost, c control.SessionCommand) (control.SessionReply, error) {
		return handle(ctx, h, c, c.Operation.(T))
	}
}

func sessionOperationHandlerFor(name string) sessionOperationHandler {
	sessionOperationHandlers.RLock()
	defer sessionOperationHandlers.RUnlock()
	return sessionOperationHandlers.byName[name]
}

var _ control.SessionClient = (*ExecutionHost)(nil)

// SessionOperation carries out one operation of the owner. Every surface comes
// through here, so an action repeated from another terminal has one effect.
func (h *ExecutionHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	reply, err := h.sessionOperation(ctx, c)
	if err != nil {
		return control.SessionReply{}, h.maskSessionError(err)
	}
	return reply, nil
}

func (h *ExecutionHost) sessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, err := h.runtime.decisionOwner(ctx); err != nil {
		return control.SessionReply{}, err
	}
	if c.ProjectID != h.runtime.ProjectIdentity() {
		return control.SessionReply{}, authz.ErrDenied
	}
	if err := c.Validate(); err != nil {
		return control.SessionReply{}, err
	}
	if err := ctx.Err(); err != nil {
		return control.SessionReply{}, err
	}
	handle := sessionOperationHandlerFor(c.Operation.Name())
	if handle == nil {
		// The request ID stays free: nothing was done under it.
		return control.SessionReply{}, fmt.Errorf("%w: %s is not available yet", model.ErrUnavailable, c.Operation.Name())
	}
	var claim control.Command
	if !c.Repeatable() {
		payload, err := json.Marshal(c.Operation)
		if err != nil {
			return control.SessionReply{}, fmt.Errorf("%w: malformed session operation", model.ErrInvalid)
		}
		digest := sha256.Sum256(payload)
		claim = control.Command{RequestID: c.RequestID, ProjectID: c.ProjectID, SessionID: c.Session,
			Operation: control.SessionClaim{Operation: c.Operation.Name(), Digest: hex.EncodeToString(digest[:])}}
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return control.SessionReply{}, fmt.Errorf("%w: the host is stopping", model.ErrUnavailable)
	}
	if claim.Operation != nil {
		if old, exists := h.commands[c.RequestID]; exists {
			receipt := h.receipts[c.RequestID]
			h.mu.Unlock()
			if old != claim {
				return control.SessionReply{}, fmt.Errorf("%w: the request ID was used for something else", model.ErrConflict)
			}
			if receipt.Session == nil {
				return control.SessionReply{RequestID: c.RequestID, State: control.Accepted}, nil
			}
			return receipt.Session.Reply, receipt.Session.Err
		}
		h.commands[c.RequestID] = claim
		h.receipts[c.RequestID] = control.Receipt{RequestID: c.RequestID, TargetID: c.Session, State: control.Accepted}
	}
	h.wg.Add(1)
	h.mu.Unlock()
	defer h.wg.Done()

	// The outcome is saved even if the handler panics, so that a repeated
	// request does not wait for ever.
	var reply control.SessionReply
	err := errors.New("the operation ended without a result")
	if claim.Operation != nil {
		defer func() {
			outcome := &control.SessionOutcome{Reply: reply, Err: err}
			receipt := control.Receipt{RequestID: c.RequestID, TargetID: c.Session, State: control.Completed, Session: outcome}
			if err != nil {
				receipt.State, outcome.Reply = control.Failed, control.SessionReply{}
			}
			h.mu.Lock()
			h.receipts[c.RequestID] = receipt
			h.mu.Unlock()
			h.hub.Publish(c.Session, 0)
		}()
	}
	reply, err = handle(ctx, h, c)
	if err == nil {
		reply, err = h.finishSessionReply(c, reply)
	}
	return reply, err
}

// finishSessionReply returns a masked copy of the handler's reply.
func (h *ExecutionHost) finishSessionReply(c control.SessionCommand, reply control.SessionReply) (control.SessionReply, error) {
	if !c.Answered(reply) {
		return control.SessionReply{}, fmt.Errorf("%s was carried out but gave no result", c.Operation.Name())
	}
	reply.RequestID, reply.State = "", control.Completed
	masked := reflect.New(reflect.TypeOf(reply)).Elem()
	if err := h.maskSessionValue(masked, reflect.ValueOf(reply)); err != nil {
		return control.SessionReply{}, fmt.Errorf("%s: %w", c.Operation.Name(), err)
	}
	reply = masked.Interface().(control.SessionReply)
	reply.RequestID = c.RequestID
	return reply, nil
}

var (
	sessionRefType  = reflect.TypeFor[control.Ref]()
	sessionPathType = reflect.TypeFor[control.ProjectPath]()
	sessionTextType = reflect.TypeFor[control.Text]()
)

// maskSessionValue copies in to out. Text and plain strings are masked. A value
// that the client has to give back is refused instead, because a masked one
// would name something else.
func (h *ExecutionHost) maskSessionValue(out, in reflect.Value) error {
	switch in.Kind() {
	case reflect.String:
		s := in.String()
		switch in.Type() {
		case sessionRefType:
			if s != "" && !control.Ref(s).Valid() {
				return errors.New("the result has an ID that cannot be shown")
			}
		case sessionPathType:
			if !control.ProjectPath(s).Valid() {
				return errors.New("the result has a file outside the project")
			}
		case sessionTextType:
			s = h.maskSessionText(s)
		default:
			s = maskSessionPaths(h.maskSessionText(s))
		}
		out.SetString(s)
	case reflect.Pointer:
		if in.IsNil() {
			return nil
		}
		out.Set(reflect.New(in.Type().Elem()))
		return h.maskSessionValue(out.Elem(), in.Elem())
	case reflect.Slice:
		// A nil list means "not known" and stays nil.
		if in.IsNil() {
			return nil
		}
		out.Set(reflect.MakeSlice(in.Type(), in.Len(), in.Len()))
		for i := range in.Len() {
			if err := h.maskSessionValue(out.Index(i), in.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		// Sets what is not exported too, as in time.Time.
		out.Set(in)
		for i := range in.NumField() {
			if in.Type().Field(i).IsExported() {
				if err := h.maskSessionValue(out.Field(i), in.Field(i)); err != nil {
					return err
				}
			}
		}
	default:
		out.Set(in)
	}
	return nil
}

func (h *ExecutionHost) maskSessionText(text string) string {
	if root := strings.TrimRight(h.runtime.ProjectRoot(), "/"); root != "" && strings.Contains(text, root) {
		text = strings.ReplaceAll(text, root+"/", "")
		// The folder itself, but not a neighbour whose name starts the same.
		whole := regexp.MustCompile(regexp.QuoteMeta(root) + `(\.?(?:[^\w.-]|$))`)
		text = whole.ReplaceAllString(text, "the project folder${1}")
	}
	return redaction.Private(text)
}

// An absolute path of two or more parts. "/compact" is a command, not a path,
// and the slashes of a web address follow a colon and another slash.
var sessionAbsolutePath = regexp.MustCompile("(^|file://|[\\s\"'`=:;,(\\[<>|])(?:~|/[^\\s\"'`:;,()\\[\\]<>|/]+)(?:/[^\\s\"'`:;,()\\[\\]<>|/]*)+")

func maskSessionPaths(text string) string {
	return sessionAbsolutePath.ReplaceAllString(text, "${1}<path>")
}

// maskSessionError keeps the kind of a refusal and a masked reason. The cause
// itself is dropped, because its text would be written out by the caller.
func (h *ExecutionHost) maskSessionError(err error) error {
	reason := maskSessionPaths(h.maskSessionText(err.Error()))
	kind := error(nil)
	switch {
	case errors.Is(err, authz.ErrDenied):
		kind = model.ErrPolicyDenied
	case errors.Is(err, os.ErrClosed):
		kind = model.ErrUnavailable
	default:
		for _, known := range []error{model.ErrInvalid, model.ErrNotFound, model.ErrConflict, model.ErrPolicyDenied, model.ErrApprovalRequired, model.ErrUnavailable, context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, known) {
				kind = known
				break
			}
		}
	}
	if kind == nil {
		return errors.New(reason)
	}
	if reason = strings.TrimPrefix(strings.TrimPrefix(reason, kind.Error()), ": "); reason == "" {
		return kind
	}
	return fmt.Errorf("%w: %s", kind, reason)
}
