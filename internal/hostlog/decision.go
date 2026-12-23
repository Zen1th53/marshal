package hostlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

// DecisionKind says who asked, which settles how long the question can live.
type DecisionKind string

const (
	// DecisionProvider is a permission request of a provider process. The
	// process waits for the answer, so the request ends with it.
	DecisionProvider DecisionKind = "provider"
	// DecisionMarshal is Marshal's own question about a plan, a review or a
	// merge. It stays open across host restarts and is only valid for the
	// revision and tree it was asked about.
	DecisionMarshal DecisionKind = "marshal"
)

// DecisionState is open until exactly one other state replaces it for good.
type DecisionState string

const (
	DecisionOpen DecisionState = "open"
	// DecisionAnswered: the owner picked Choice.
	DecisionAnswered DecisionState = "answered"
	// DecisionWithdrawn: whoever asked took the question back.
	DecisionWithdrawn DecisionState = "withdrawn"
	// DecisionEnded: the provider process that asked is gone.
	DecisionEnded DecisionState = "ended"
)

// Kinds of the journal records that announce a change. Their payload is a small
// JSON object with the decision's id, kind, state, choice and surface. The
// question and the owner's message are read with Decisions.Get.
const (
	RecordDecisionOpened = "decision.opened"
	RecordDecisionClosed = "decision.closed"
)

const (
	maxDecisionText    = 64 << 10 // question, message
	maxDecisionChoices = 16
)

// Reasons why a decision is not taken. None of them changes anything.
var (
	// ErrNoDecision: no such decision, or it closed so long ago that its
	// session's history was cut.
	ErrNoDecision = errors.New("there is no such decision")
	// ErrDecisionForeign: the answer names another owner, project, session,
	// turn, call or input than the question it points to.
	ErrDecisionForeign = errors.New("the answer belongs to a different question")
	// ErrDecisionStale: the work changed after the question was asked.
	ErrDecisionStale = errors.New("the work changed after this question was asked; it needs a new review")
	// ErrDecisionAnswered: another answer was first.
	ErrDecisionAnswered = errors.New("the question was already answered")
	// ErrDecisionWithdrawn: the question was taken back.
	ErrDecisionWithdrawn = errors.New("the question was withdrawn")
	// ErrDecisionEnded: the process that asked is gone and cannot hear an answer.
	ErrDecisionEnded = errors.New("the agent that asked has ended, so the question can no longer be answered")
	// ErrDecisionChoice: the answer is not one of the offered choices.
	ErrDecisionChoice = errors.New("the answer is not one of the offered choices")
	// ErrDecisionConflict: the id was used for a question with other content.
	ErrDecisionConflict = errors.New("the decision id was already used for another question")
	// ErrDecisionOpen: a check of a decision nobody answered yet.
	ErrDecisionOpen = errors.New("the question is not answered yet")
)

// DecisionBinding is everything an answer must agree with. A client sends back
// the binding of the question it displayed.
type DecisionBinding struct {
	Kind    DecisionKind
	Owner   string // the only identity that may answer
	Project string
	Session string
	// Generation is the provider process that asked; 0 for Marshal's questions.
	Generation uint64
	// Revision and Tree say which state of the work the question is about.
	// Marshal's questions need both. On a provider request an empty value
	// means that it does not depend on that part.
	Revision, Tree string
	Turn, Call     string // provider requests, when known
	Digest         string // of the exact input the owner is asked about
}

// DecisionQuestion is what Open records.
type DecisionQuestion struct {
	// ID is chosen by the caller, so that asking again after a lost reply does
	// not put the question twice. A new question needs a new ID.
	ID string
	DecisionBinding
	// Ask is the driver's own id of a provider request.
	Ask     string
	Choices []string
	// Question is the masked text shown to the owner.
	Question Payload
}

// Decision is a recorded question and what became of it.
type Decision struct {
	DecisionQuestion
	HostEpoch string // the host run that asked
	Seq       uint64 // journal record that opened it
	OpenedAt  time.Time

	State DecisionState
	// Choice, Message and Surface are set when it was answered.
	Choice  string
	Message Payload
	Surface string
	// ClosedSeq is 0 while it is open. It is also 0 for a request of an
	// earlier host run until EndRequests recorded its end.
	ClosedSeq uint64
	ClosedAt  time.Time
}

// DecisionAnswer is the owner's answer to the question ID points to.
type DecisionAnswer struct {
	ID string
	DecisionBinding
	Choice  string
	Message Payload // optional, masked by the caller
	Surface string  // where it was given, for example "terminal" or "web"
}

// DecisionFacts is the state of the work now, read by the caller.
type DecisionFacts struct {
	Generation     uint64 // the session's running provider process
	Revision, Tree string
}

// Decisions keeps the owner's decisions of one journal. Every change commits
// together with the journal record that announces it. Open decisions survive
// Cut.
//
// Nothing here has a time limit: a question stays open until it is answered,
// withdrawn, or its provider process ends.
type Decisions struct{ s *Store }

// The table belongs to this file and holds the current state; an older build
// of the same format ignores it.
const createDecisions = `
CREATE TABLE IF NOT EXISTS decisions (
	id         TEXT PRIMARY KEY,
	kind       TEXT NOT NULL CHECK (kind IN ('provider', 'marshal')),
	owner      TEXT NOT NULL,
	session    TEXT NOT NULL,
	generation INTEGER NOT NULL,
	revision   TEXT NOT NULL,
	tree       TEXT NOT NULL,
	turn       TEXT NOT NULL,
	call       TEXT NOT NULL,
	digest     TEXT NOT NULL,
	ask        TEXT NOT NULL,
	choices    TEXT NOT NULL,
	question   BLOB NOT NULL,
	host_epoch TEXT NOT NULL,
	seq        INTEGER NOT NULL,
	opened_at  INTEGER NOT NULL,
	state      TEXT NOT NULL CHECK (state IN ('open', 'answered', 'withdrawn', 'ended')),
	choice     TEXT NOT NULL DEFAULT '',
	message    BLOB NOT NULL DEFAULT x'',
	surface    TEXT NOT NULL DEFAULT '',
	closed_seq INTEGER NOT NULL DEFAULT 0,
	closed_at  INTEGER NOT NULL DEFAULT 0,
	CHECK ((state = 'open') = (closed_seq = 0)),
	CHECK ((state = 'answered') = (choice != ''))
) STRICT;
CREATE INDEX IF NOT EXISTS decisions_by_session ON decisions (session, state);`

const selectDecision = `
SELECT id, kind, owner, session, generation, revision, tree, turn, call, digest, ask, choices, question,
       host_epoch, seq, opened_at, state, choice, message, surface, closed_seq, closed_at FROM decisions `

// Decisions returns the journal's decisions.
func (s *Store) Decisions(ctx context.Context) (*Decisions, error) {
	if err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, createDecisions)
		return err
	}); err != nil {
		return nil, fmt.Errorf("prepare the decisions: %w", err)
	}
	return &Decisions{s}, nil
}

func (s *Store) scanDecision(row interface{ Scan(...any) error }) (Decision, error) {
	var d Decision
	var choices, question, message []byte
	var opened, closed int64
	err := row.Scan(&d.ID, &d.Kind, &d.Owner, &d.Session, &d.Generation, &d.Revision, &d.Tree, &d.Turn, &d.Call, &d.Digest, &d.Ask, &choices, &question,
		&d.HostEpoch, &d.Seq, &opened, &d.State, &d.Choice, &message, &d.Surface, &d.ClosedSeq, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return Decision{}, ErrNoDecision
	}
	if err != nil {
		return Decision{}, err
	}
	if err := json.Unmarshal(choices, &d.Choices); err != nil {
		return Decision{}, fmt.Errorf("%w: a decision has unreadable choices", ErrDamaged)
	}
	d.Project, d.Question, d.Message = s.project, blob(question), blob(message)
	d.OpenedAt = time.Unix(0, opened).UTC()
	if d.ClosedSeq != 0 {
		d.ClosedAt = time.Unix(0, closed).UTC()
	}
	// The process died with its host, whether or not anybody recorded it.
	if d.State == DecisionOpen && d.Kind == DecisionProvider && d.HostEpoch != s.epoch {
		d.State = DecisionEnded
	}
	return d, nil
}

func (q *DecisionQuestion) check(s *Store) error {
	if err := errors.Join(
		checkText("decision id", q.ID, maxID, false),
		checkText("owner", q.Owner, maxLink, false),
		checkText("session", q.Session, maxID, false),
		checkText("digest", q.Digest, maxLink, false),
		checkText("revision", q.Revision, maxLink, q.Kind == DecisionProvider),
		checkText("tree", q.Tree, maxLink, q.Kind == DecisionProvider),
		checkText("turn", q.Turn, maxLink, true),
		checkText("call", q.Call, maxLink, true),
		checkText("ask", q.Ask, maxLink, q.Kind == DecisionMarshal),
	); err != nil {
		return err
	}
	if q.Project != s.project {
		return fmt.Errorf("%w: the question belongs to another project", ErrInvalid)
	}
	switch q.Kind {
	case DecisionProvider:
		if q.Generation == 0 || q.Generation > math.MaxInt64 {
			return fmt.Errorf("%w: a provider request needs the generation of its process", ErrInvalid)
		}
	case DecisionMarshal:
		if q.Generation != 0 || q.Turn != "" || q.Call != "" || q.Ask != "" {
			return fmt.Errorf("%w: Marshal's question names a provider process", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown kind of decision", ErrInvalid)
	}
	if len(q.Question) == 0 || len(q.Question) > maxDecisionText {
		return fmt.Errorf("%w: a question has 1 to %d bytes, not %d", ErrInvalid, maxDecisionText, len(q.Question))
	}
	if len(q.Choices) == 0 || len(q.Choices) > maxDecisionChoices {
		return fmt.Errorf("%w: a question offers 1 to %d choices, not %d", ErrInvalid, maxDecisionChoices, len(q.Choices))
	}
	for i, choice := range q.Choices {
		if err := checkText("choice", choice, maxKind, false); err != nil {
			return err
		}
		if slices.Contains(q.Choices[:i], choice) {
			return fmt.Errorf("%w: a choice is offered twice", ErrInvalid)
		}
	}
	return nil
}

func (q *DecisionQuestion) same(other *DecisionQuestion) bool {
	return q.ID == other.ID && q.DecisionBinding == other.DecisionBinding && q.Ask == other.Ask &&
		slices.Equal(q.Choices, other.Choices) && slices.Equal(q.Question, other.Question)
}

// Open records a question. Opening the same question again returns it as it is
// now, which can be closed; the same ID with other content is refused.
func (l *Decisions) Open(ctx context.Context, q DecisionQuestion) (Decision, error) {
	if err := q.check(l.s); err != nil {
		return Decision{}, fmt.Errorf("record a decision: %w", err)
	}
	var d Decision
	err := l.s.write(ctx, func(tx *sql.Tx) (err error) {
		// Closed decisions are history. They go when their session's history
		// was cut, so that a cut really frees the space.
		if _, err := tx.ExecContext(ctx, `
DELETE FROM decisions WHERE state != 'open'
AND closed_seq <= (SELECT cut FROM sessions WHERE sessions.session = decisions.session)`); err != nil {
			return err
		}
		d, err = l.get(ctx, tx, q.ID)
		if err == nil && !d.same(&q) {
			return ErrDecisionConflict
		}
		if !errors.Is(err, ErrNoDecision) {
			return err
		}
		d = Decision{DecisionQuestion: q, HostEpoch: l.s.epoch, State: DecisionOpen}
		record, err := l.announce(ctx, tx, RecordDecisionOpened, d)
		if err != nil {
			return err
		}
		d.Seq, d.OpenedAt = record.Seq, record.At
		d.Choices, d.Question = slices.Clone(q.Choices), slices.Clone(q.Question)
		choices, err := json.Marshal(q.Choices)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO decisions (id, kind, owner, session, generation, revision, tree, turn, call, digest, ask, choices, question, host_epoch, seq, opened_at, state)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open')`,
			q.ID, q.Kind, q.Owner, q.Session, q.Generation, q.Revision, q.Tree, q.Turn, q.Call, q.Digest, q.Ask,
			string(choices), blob(q.Question), d.HostEpoch, d.Seq, d.OpenedAt.UnixNano())
		return err
	})
	if err != nil {
		return Decision{}, fmt.Errorf("record a decision: %w", err)
	}
	return d, nil
}

func (l *Decisions) get(ctx context.Context, tx *sql.Tx, id string) (Decision, error) {
	return l.s.scanDecision(tx.QueryRowContext(ctx, selectDecision+"WHERE id = ?", id))
}

// Get returns one decision.
func (l *Decisions) Get(ctx context.Context, id string) (Decision, error) {
	d, err := l.s.scanDecision(l.s.db.QueryRowContext(ctx, selectDecision+"WHERE id = ?", id))
	if err != nil {
		return Decision{}, fmt.Errorf("read a decision: %w", describe(err))
	}
	return d, nil
}

// Pending lists what the owner can still answer, oldest first. An empty session
// means all sessions.
func (l *Decisions) Pending(ctx context.Context, session string) ([]Decision, error) {
	rows, err := l.s.db.QueryContext(ctx, selectDecision+"WHERE state = 'open' AND (? = '' OR session = ?) ORDER BY opened_at, session, seq", session, session)
	if err != nil {
		return nil, fmt.Errorf("list the decisions: %w", describe(err))
	}
	defer rows.Close()
	var pending []Decision
	for rows.Next() {
		d, err := l.s.scanDecision(rows)
		if err != nil {
			return nil, fmt.Errorf("list the decisions: %w", describe(err))
		}
		if d.State == DecisionOpen {
			pending = append(pending, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the decisions: %w", describe(err))
	}
	return pending, nil
}

// closedReason is why d takes no answer any more, or nil while it is open.
func (d *Decision) closedReason() error {
	switch d.State {
	case DecisionOpen:
		return nil
	case DecisionAnswered:
		if d.Surface != "" {
			return fmt.Errorf("%w (%s)", ErrDecisionAnswered, d.Surface)
		}
		return ErrDecisionAnswered
	case DecisionWithdrawn:
		return ErrDecisionWithdrawn
	default:
		return ErrDecisionEnded
	}
}

// holds says whether d still fits the state of the work.
func (l *Decisions) holds(d *Decision, now DecisionFacts) error {
	if d.Kind == DecisionProvider && (d.HostEpoch != l.s.epoch || d.Generation != now.Generation) {
		return ErrDecisionEnded
	}
	if d.Revision != "" && d.Revision != now.Revision {
		return fmt.Errorf("%w (revision)", ErrDecisionStale)
	}
	if d.Tree != "" && d.Tree != now.Tree {
		return fmt.Errorf("%w (files)", ErrDecisionStale)
	}
	return nil
}

func (l *Decisions) refusal(d *Decision, a *DecisionAnswer, now DecisionFacts) error {
	if a.DecisionBinding != d.DecisionBinding {
		// The same question seen at another state of the work is old, not foreign.
		shown := a.DecisionBinding
		shown.Revision, shown.Tree = d.Revision, d.Tree
		if shown == d.DecisionBinding {
			return ErrDecisionStale
		}
		return ErrDecisionForeign
	}
	if err := d.closedReason(); err != nil {
		return err
	}
	if err := l.holds(d, now); err != nil {
		return err
	}
	if !slices.Contains(d.Choices, a.Choice) {
		return ErrDecisionChoice
	}
	return nil
}

// Answer records the owner's answer. For each question exactly one Answer
// returns without an error, and only its caller may act on the choice, once.
// Every other answer is refused with a reason and changes nothing. A refused
// caller also gets the decision as it stands, unless the answer was foreign.
//
// After any error the choice must not be acted on, even if a later read shows
// it: a failure during the commit leaves open whether it was recorded.
func (l *Decisions) Answer(ctx context.Context, a DecisionAnswer, now DecisionFacts) (Decision, error) {
	ctx = Settling(ctx)
	err := checkText("surface", a.Surface, maxKind, true)
	if err == nil && len(a.Message) > maxDecisionText {
		err = fmt.Errorf("%w: a message of %d bytes is over the limit of %d", ErrInvalid, len(a.Message), maxDecisionText)
	}
	if err != nil {
		return Decision{}, fmt.Errorf("answer a decision: %w", err)
	}
	var before, after Decision
	err = l.s.write(ctx, func(tx *sql.Tx) (err error) {
		found, err := l.get(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		err = l.refusal(&found, &a, now)
		if !errors.Is(err, ErrDecisionForeign) {
			before = found
		}
		if err != nil {
			return err
		}
		found.State, found.Choice, found.Message, found.Surface = DecisionAnswered, a.Choice, slices.Clone(blob(a.Message)), a.Surface
		after, err = l.settle(ctx, tx, found)
		return err
	})
	if err != nil {
		return before, fmt.Errorf("answer a decision: %w", err)
	}
	return after, nil
}

// settle writes the final state of a decision that was open in this transaction.
func (l *Decisions) settle(ctx context.Context, tx *sql.Tx, d Decision) (Decision, error) {
	record, err := l.announce(ctx, tx, RecordDecisionClosed, d)
	if err != nil {
		return Decision{}, err
	}
	d.ClosedSeq, d.ClosedAt = record.Seq, record.At
	result, err := tx.ExecContext(ctx, `
UPDATE decisions SET state = ?, choice = ?, message = ?, surface = ?, closed_seq = ?, closed_at = ?
WHERE id = ? AND state = 'open'`, d.State, d.Choice, blob(d.Message), d.Surface, d.ClosedSeq, d.ClosedAt.UnixNano(), d.ID)
	if err != nil {
		return Decision{}, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return Decision{}, errors.Join(errors.New("the decision was not open"), err)
	}
	return d, nil
}

func (l *Decisions) announce(ctx context.Context, tx *sql.Tx, kind string, d Decision) (Record, error) {
	payload, err := json.Marshal(struct {
		ID      string        `json:"id"`
		Kind    DecisionKind  `json:"kind"`
		State   DecisionState `json:"state"`
		Choice  string        `json:"choice,omitempty"`
		Surface string        `json:"surface,omitempty"`
	}{d.ID, d.Kind, d.State, d.Choice, d.Surface})
	if err != nil {
		return Record{}, err
	}
	records, err := l.s.appendTx(ctx, tx, d.Session, []Entry{{
		Generation: d.Generation, Turn: d.Turn, Call: d.Call, Kind: kind, Payload: payload,
	}})
	if err != nil {
		return Record{}, err
	}
	return records[0], nil
}

// Withdraw closes a question because whoever asked took it back. It is neither
// a yes nor a no, and it is not for a question that merely waited long. A closed
// question is left as it is and the reason is returned.
func (l *Decisions) Withdraw(ctx context.Context, id string) (Decision, error) {
	ctx = Settling(ctx)
	var before, after Decision
	err := l.s.write(ctx, func(tx *sql.Tx) (err error) {
		if before, err = l.get(ctx, tx, id); err != nil {
			return err
		}
		if err := before.closedReason(); err != nil {
			return err
		}
		d := before
		d.State = DecisionWithdrawn
		after, err = l.settle(ctx, tx, d)
		return err
	})
	if err != nil {
		return before, fmt.Errorf("withdraw a decision: %w", err)
	}
	return after, nil
}

// EndRequests closes the provider requests of a session whose process is gone:
// those of earlier host runs, and those of this run up to the given generation.
// Marshal's own questions stay open. It returns what it closed.
func (l *Decisions) EndRequests(ctx context.Context, session string, through uint64) ([]Decision, error) {
	ctx = Settling(ctx)
	if through > math.MaxInt64 {
		return nil, fmt.Errorf("end the provider requests: %w: generation is too large", ErrInvalid)
	}
	var ended []Decision
	err := l.s.write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, selectDecision+`
WHERE session = ? AND state = 'open' AND kind = 'provider' AND (host_epoch != ? OR generation <= ?) ORDER BY seq`, session, l.s.epoch, through)
		if err != nil {
			return err
		}
		defer rows.Close()
		var gone []Decision
		for rows.Next() {
			d, err := l.s.scanDecision(rows)
			if err != nil {
				return err
			}
			gone = append(gone, d)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, d := range gone {
			d.State = DecisionEnded
			if d, err = l.settle(ctx, tx, d); err != nil {
				return err
			}
			ended = append(ended, d)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("end the provider requests: %w", err)
	}
	return ended, nil
}

// Check returns an answered decision if it still fits the state of the work.
// Whoever acts on a recorded answer later asks this first.
func (l *Decisions) Check(ctx context.Context, id string, now DecisionFacts) (Decision, error) {
	d, err := l.Get(ctx, id)
	if err != nil {
		return Decision{}, err
	}
	switch d.State {
	case DecisionAnswered:
		err = l.holds(&d, now)
	case DecisionOpen:
		err = ErrDecisionOpen
	default:
		err = d.closedReason()
	}
	if err != nil {
		return d, fmt.Errorf("check a decision: %w", err)
	}
	return d, nil
}

// ProviderMessages returns the newest answered provider requests with words
// after a journal position, in the order the owner answered them.
func (l *Decisions) ProviderMessages(ctx context.Context, session, owner, choice string, after uint64, limit int) ([]Decision, error) {
	rows, err := l.s.db.QueryContext(ctx, selectDecision+`
WHERE session = ? AND owner = ? AND kind = 'provider' AND state = 'answered'
AND choice = ? AND length(message) > 0 AND closed_seq > ?
ORDER BY closed_seq DESC LIMIT ?`, session, owner, choice, after, limit)
	if err != nil {
		return nil, describe(err)
	}
	defer rows.Close()
	var found []Decision
	for rows.Next() {
		d, err := l.s.scanDecision(rows)
		if err != nil {
			return nil, describe(err)
		}
		found = append(found, d)
	}
	if err := rows.Err(); err != nil {
		return nil, describe(err)
	}
	slices.Reverse(found)
	return found, nil
}
