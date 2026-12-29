package conversation

import (
	"embed"
	"io/fs"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/waiting"
	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	needs    Needs
	sessions *session.Keeper
	seconds  *session.Keeper // of the second model, where two are chosen
	book     *history.Book
	board    *watch.Board[Question] // what Watch tells

	mu       sync.Mutex
	running  map[string]*running     // by conversation
	prepared string                  // the conversation to come for which a session was opened; see Prepare
	looked   string                  // an earlier conversation with a session that got no message yet; see PrepareFor
	limits   map[Voice]time.Time     // until when a model has no limit left as the adviser
	left     map[string][]leftBehind // what was chosen before, by conversation; see heard
	deleting map[string]bool
	closed   bool

	choosing sync.Mutex // held while a turn takes over who answers, and while that is changed

	line     *waiting.Line
	sending  sync.Mutex     // held while a waiting message is taken to be sent
	making   sync.Mutex     // held while room is made
	room     int64          // how many bytes the saved conversations may take
	spare    time.Duration  // added to the reset of a limit
	look     time.Duration  // how often a question about a limit looks whether the reset has come
	every    time.Duration  // how often a reply is saved while it comes
	patience time.Duration  // how long an engine may take to accept an addition
	within   within         // how long the adviser may take
	grace    time.Duration  // how long Marshal waits to hear that a question that it could not refuse is gone
	tidying  sync.WaitGroup // what still writes after a turn has ended
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "conversation", Nodes: nodes} }
